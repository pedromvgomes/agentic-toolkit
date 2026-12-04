package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

const (
	labelsPath       = "/repos/acme/widgets/labels"
	labelsPageLength = 100
)

// labelRequest is one request a label server received, its path as sent on
// the wire so that the escaping of a label name is what is compared.
type labelRequest struct {
	method string
	path   string
	query  string
	auth   string
	body   string
}

// labelServer answers every request with answer and records what it was
// asked.
type labelServer struct {
	mu       sync.Mutex
	requests []labelRequest
}

func (s *labelServer) recorded() []labelRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]labelRequest(nil), s.requests...)
}

func serveLabels(t *testing.T, answer func(n int, r *http.Request) (int, string)) (string, *labelServer) {
	t.Helper()
	s := &labelServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read the request body: %v", err)
		}
		s.mu.Lock()
		s.requests = append(s.requests, labelRequest{
			method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery,
			auth: r.Header.Get("Authorization"), body: string(raw),
		})
		n := len(s.requests)
		s.mu.Unlock()
		status, body := answer(n, r)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, s
}

// labelsJSON renders a page of labels numbered from first.
func labelsJSON(first, count int) string {
	items := make([]string, count)
	for i := range items {
		items[i] = fmt.Sprintf(`{"id":%d,"name":"label-%d","color":"ededed","description":"number %d","default":false}`,
			first+i, first+i, first+i)
	}
	return "[" + strings.Join(items, ",") + "]"
}

func labelReader(t *testing.T, base string) *githubapp.ReadClient {
	t.Helper()
	c, err := githubapp.NewReadClient("ghp_reader", "acme/widgets", githubapp.WithBaseURL(base))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func labelWriter(t *testing.T, base string) *githubapp.LabelClient {
	t.Helper()
	c, err := githubapp.NewLabelClient("ghp_writer", "acme/widgets", githubapp.WithBaseURL(base))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A label missing from the list reads as one to create, so a read that
// stopped after the first page would have every later label created again.
func TestEveryPageOfLabelsIsRead(t *testing.T) {
	base, srv := serveLabels(t, func(n int, _ *http.Request) (int, string) {
		if n == 1 {
			return 200, labelsJSON(1, labelsPageLength)
		}
		return 200, labelsJSON(1+labelsPageLength, 3)
	})
	labels, err := labelReader(t, base).ReadLabels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(labels) != labelsPageLength+3 {
		t.Fatalf("read %d labels across two pages, want %d", len(labels), labelsPageLength+3)
	}
	if last := labels[len(labels)-1]; last != (githubapp.Label{Name: "label-103", Color: "ededed", Description: "number 103"}) {
		t.Errorf("the last label read is %+v", last)
	}
	reqs := srv.recorded()
	if len(reqs) != 2 {
		t.Fatalf("made %d requests, want one per page", len(reqs))
	}
	for i, req := range reqs {
		if req.method != http.MethodGet || req.path != labelsPath {
			t.Errorf("request %d was %s %s", i+1, req.method, req.path)
		}
		if req.query != fmt.Sprintf("page=%d&per_page=%d", i+1, labelsPageLength) {
			t.Errorf("request %d asked for %s", i+1, req.query)
		}
		if req.auth != "Bearer ghp_reader" {
			t.Errorf("request %d was sent with %q, not the token the client was built with", i+1, req.auth)
		}
	}
}

func TestARepositoryWithNoLabelsReadsAsNone(t *testing.T) {
	base, srv := serveLabels(t, func(int, *http.Request) (int, string) { return 200, `[]` })
	labels, err := labelReader(t, base).ReadLabels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(labels) != 0 {
		t.Errorf("read %v from an empty page", labels)
	}
	if n := len(srv.recorded()); n != 1 {
		t.Errorf("made %d requests for an empty list", n)
	}
}

// A list still going after the bound is refused rather than returned short:
// the labels past it would read as missing.
func TestALabelListThatDoesNotEndIsRefused(t *testing.T) {
	base, srv := serveLabels(t, func(n int, _ *http.Request) (int, string) {
		return 200, labelsJSON(1+(n-1)*labelsPageLength, labelsPageLength)
	})
	labels, err := labelReader(t, base).ReadLabels(context.Background())
	if err == nil {
		t.Fatalf("a list that never ended was returned as %d labels", len(labels))
	}
	if !strings.Contains(err.Error(), "did not end") {
		t.Errorf("the refusal does not say why: %v", err)
	}
	if got := len(srv.recorded()); got != 40 {
		t.Errorf("made %d requests before refusing, want 40", got)
	}
}

// A list whose last page is the final page the read allows, and is short, is
// complete.
func TestAListEndingOnTheLastAllowedPageIsRead(t *testing.T) {
	const lastPage = 40
	base, srv := serveLabels(t, func(n int, _ *http.Request) (int, string) {
		if n < lastPage {
			return 200, labelsJSON(1+(n-1)*labelsPageLength, labelsPageLength)
		}
		return 200, labelsJSON(1+(n-1)*labelsPageLength, 2)
	})
	labels, err := labelReader(t, base).ReadLabels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := (lastPage-1)*labelsPageLength + 2; len(labels) != want {
		t.Errorf("read %d labels, want %d", len(labels), want)
	}
	if got := len(srv.recorded()); got != lastPage {
		t.Errorf("made %d requests, want %d", got, lastPage)
	}
}

func TestARefusedLabelReadIsClassified(t *testing.T) {
	base, _ := serveLabels(t, func(int, *http.Request) (int, string) { return 404, `{"message":"Not Found"}` })
	_, err := labelReader(t, base).ReadLabels(context.Background())
	if !errors.Is(err, githubapp.ErrNotFound) {
		t.Errorf("a 404 on the label read is %v, not ErrNotFound", err)
	}
}

func decodeBody(t *testing.T, raw string) map[string]any {
	t.Helper()
	var sent map[string]any
	if err := json.Unmarshal([]byte(raw), &sent); err != nil {
		t.Fatalf("the request body is not JSON: %v\n%s", err, raw)
	}
	return sent
}

func TestALabelIsCreatedWithItsNameColourAndDescription(t *testing.T) {
	base, srv := serveLabels(t, func(int, *http.Request) (int, string) {
		return 201, `{"id":1,"name":"agtk:queued","color":"0e8a16","description":"Ready"}`
	})
	err := labelWriter(t, base).CreateLabel(context.Background(),
		githubapp.Label{Name: "agtk:queued", Color: "0e8a16", Description: "Ready"})
	if err != nil {
		t.Fatal(err)
	}
	reqs := srv.recorded()
	if len(reqs) != 1 {
		t.Fatalf("made %d requests to create one label", len(reqs))
	}
	if reqs[0].method != http.MethodPost || reqs[0].path != labelsPath {
		t.Errorf("created a label with %s %s", reqs[0].method, reqs[0].path)
	}
	if reqs[0].auth != "Bearer ghp_writer" {
		t.Errorf("created a label with %q, not the token the client was built with", reqs[0].auth)
	}
	want := map[string]any{"name": "agtk:queued", "color": "0e8a16", "description": "Ready"}
	if got := decodeBody(t, reqs[0].body); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("sent %v, want %v", got, want)
	}
}

// The label is addressed by its current name, escaped as one path segment, and
// renamed through new_name. An empty description is sent, so it clears the one
// the label carries.
func TestALabelIsUpdatedByItsCurrentName(t *testing.T) {
	base, srv := serveLabels(t, func(int, *http.Request) (int, string) { return 200, `{}` })
	err := labelWriter(t, base).UpdateLabel(context.Background(), "agtk: running/old",
		githubapp.Label{Name: "agtk:in-progress", Color: "fbca04"})
	if err != nil {
		t.Fatal(err)
	}
	reqs := srv.recorded()
	if len(reqs) != 1 {
		t.Fatalf("made %d requests to update one label", len(reqs))
	}
	if reqs[0].method != http.MethodPatch || reqs[0].path != labelsPath+"/agtk:%20running%2Fold" {
		t.Errorf("updated a label with %s %s", reqs[0].method, reqs[0].path)
	}
	want := map[string]any{"new_name": "agtk:in-progress", "color": "fbca04", "description": ""}
	if got := decodeBody(t, reqs[0].body); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("sent %v, want %v", got, want)
	}
}

// A sync that creates a label someone else created a moment earlier matches
// this exact message to tell the collision from any other refusal, so a
// change to how an error body is read has to change this test too.
func TestACreateOfALabelThatExistsIsAnAlreadyExistsError(t *testing.T) {
	base, _ := serveLabels(t, func(int, *http.Request) (int, string) {
		return 422, `{"message":"Validation Failed","errors":[{"resource":"Label","code":"already_exists","field":"name"}]}`
	})
	err := labelWriter(t, base).CreateLabel(context.Background(), githubapp.Label{Name: "agtk:queued", Color: "0e8a16"})
	var apiErr *githubapp.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("a refused create is %v, not a *githubapp.Error", err)
	}
	if apiErr.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("status %d", apiErr.StatusCode)
	}
	if apiErr.Message != "Validation Failed; Label name already_exists" {
		t.Errorf("Message is %q", apiErr.Message)
	}
}

func TestARefusedLabelUpdateIsAnError(t *testing.T) {
	base, _ := serveLabels(t, func(int, *http.Request) (int, string) {
		return 403, `{"message":"Resource not accessible by personal access token"}`
	})
	err := labelWriter(t, base).UpdateLabel(context.Background(), "agtk:queued", githubapp.Label{Name: "agtk:queued"})
	var apiErr *githubapp.Error
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusForbidden || apiErr.Method != http.MethodPatch {
		t.Fatalf("a refused update is %v", err)
	}
}

// A label with no name, or an update that names no label, is refused before
// anything is sent.
func TestALabelWriteWithNoNameNeverReachesTheNetwork(t *testing.T) {
	base, srv := serveLabels(t, func(int, *http.Request) (int, string) { return 200, `{}` })
	c := labelWriter(t, base)
	ctx := context.Background()
	if err := c.CreateLabel(ctx, githubapp.Label{Name: "  "}); err == nil {
		t.Error("a label with no name was created")
	}
	if err := c.UpdateLabel(ctx, "", githubapp.Label{Name: "agtk:queued"}); err == nil {
		t.Error("an update naming no label was sent")
	}
	if err := c.UpdateLabel(ctx, "agtk:queued", githubapp.Label{}); err == nil {
		t.Error("a label was renamed to nothing")
	}
	if n := len(srv.recorded()); n != 0 {
		t.Errorf("%d requests were made", n)
	}
}

func TestALabelClientRefusesAnEmptyToken(t *testing.T) {
	for _, token := range []string{"", "   ", "\n"} {
		if _, err := githubapp.NewLabelClient(token, "acme/widgets"); err == nil {
			t.Errorf("token %s was accepted", strconv.Quote(token))
		}
	}
}

// The label is addressed by its name, escaped as one path segment, so a name
// carrying a slash or a space deletes that label and no other path.
func TestALabelIsDeletedByItsEscapedName(t *testing.T) {
	base, srv := serveLabels(t, func(int, *http.Request) (int, string) { return 204, `` })
	if err := labelWriter(t, base).DeleteLabel(context.Background(), "agtk: running/old"); err != nil {
		t.Fatal(err)
	}
	reqs := srv.recorded()
	if len(reqs) != 1 {
		t.Fatalf("made %d requests to delete one label", len(reqs))
	}
	if reqs[0].method != http.MethodDelete || reqs[0].path != labelsPath+"/agtk:%20running%2Fold" {
		t.Errorf("deleted a label with %s %s", reqs[0].method, reqs[0].path)
	}
	if reqs[0].auth != "Bearer ghp_writer" {
		t.Errorf("deleted a label with %q, not the token the client was built with", reqs[0].auth)
	}
}

func TestALabelIsAddedToAnIssueOneAtATime(t *testing.T) {
	base, srv := serveLabels(t, func(int, *http.Request) (int, string) { return 200, `[]` })
	if err := labelWriter(t, base).AddLabelToIssue(context.Background(), 42, "agtk:in-progress"); err != nil {
		t.Fatal(err)
	}
	reqs := srv.recorded()
	if len(reqs) != 1 {
		t.Fatalf("made %d requests to label one issue", len(reqs))
	}
	if reqs[0].method != http.MethodPost || reqs[0].path != "/repos/acme/widgets/issues/42/labels" {
		t.Errorf("labelled an issue with %s %s", reqs[0].method, reqs[0].path)
	}
	if reqs[0].auth != "Bearer ghp_writer" {
		t.Errorf("labelled an issue with %q, not the token the client was built with", reqs[0].auth)
	}
	want := map[string]any{"labels": []any{"agtk:in-progress"}}
	if got := decodeBody(t, reqs[0].body); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("sent %v, want %v", got, want)
	}
}

// The trust check judges who queued an item by who applied agtk:queued, so
// the label client never applies it, in any spelling GitHub would match.
func TestAnIssueIsNeverQueuedThroughTheLabelClient(t *testing.T) {
	base, srv := serveLabels(t, func(int, *http.Request) (int, string) { return 200, `[]` })
	c := labelWriter(t, base)
	for _, label := range []string{"agtk:queued", "AGTK:Queued", " agtk:queued "} {
		if err := c.AddLabelToIssue(context.Background(), 42, label); err == nil {
			t.Errorf("%q was applied to an issue", label)
		}
	}
	if n := len(srv.recorded()); n != 0 {
		t.Errorf("%d requests were made", n)
	}
}

func TestARefusedLabelDeleteIsAnError(t *testing.T) {
	base, _ := serveLabels(t, func(int, *http.Request) (int, string) { return 404, `{"message":"Not Found"}` })
	err := labelWriter(t, base).DeleteLabel(context.Background(), "agtk:gone")
	var apiErr *githubapp.Error
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound || apiErr.Method != http.MethodDelete {
		t.Fatalf("a refused delete is %v", err)
	}
}

// A delete naming no label, or an issue label with no label or no issue, is
// refused before anything is sent.
func TestADeleteOrIssueLabelWithNoNameNeverReachesTheNetwork(t *testing.T) {
	base, srv := serveLabels(t, func(int, *http.Request) (int, string) { return 200, `{}` })
	c := labelWriter(t, base)
	ctx := context.Background()
	if err := c.DeleteLabel(ctx, " "); err == nil {
		t.Error("a delete naming no label was sent")
	}
	if err := c.AddLabelToIssue(ctx, 42, ""); err == nil {
		t.Error("an issue was labelled with nothing")
	}
	if err := c.AddLabelToIssue(ctx, 0, "agtk:in-progress"); err == nil {
		t.Error("issue 0 was labelled")
	}
	if n := len(srv.recorded()); n != 0 {
		t.Errorf("%d requests were made", n)
	}
}

func TestALabelIsRemovedFromAnIssueWithTheCallersToken(t *testing.T) {
	base, srv := serveLabels(t, func(int, *http.Request) (int, string) { return 200, `[]` })
	if err := labelWriter(t, base).RemoveLabelFromIssue(context.Background(), 42, "agtk:in-progress"); err != nil {
		t.Fatal(err)
	}
	reqs := srv.recorded()
	if len(reqs) != 1 {
		t.Fatalf("made %d requests to unlabel one issue", len(reqs))
	}
	if reqs[0].method != http.MethodDelete || reqs[0].path != "/repos/acme/widgets/issues/42/labels/agtk:in-progress" {
		t.Errorf("unlabelled an issue with %s %s", reqs[0].method, reqs[0].path)
	}
	if reqs[0].auth != "Bearer ghp_writer" {
		t.Errorf("unlabelled an issue with %q, not the token the client was built with", reqs[0].auth)
	}
}

// Taking agtk:queued off withdraws a queuing and vouches for nothing, so it is
// sent like any other label.
func TestQueuedMayBeRemovedFromAnIssue(t *testing.T) {
	base, srv := serveLabels(t, func(int, *http.Request) (int, string) { return 200, `[]` })
	if err := labelWriter(t, base).RemoveLabelFromIssue(context.Background(), 42, "agtk:queued"); err != nil {
		t.Fatal(err)
	}
	if n := len(srv.recorded()); n != 1 {
		t.Errorf("%d requests were made to remove agtk:queued", n)
	}
}

// A label the issue does not carry leaves it as the caller wanted it.
func TestRemovingALabelAnIssueDoesNotCarryIsNotAnError(t *testing.T) {
	base, _ := serveLabels(t, func(int, *http.Request) (int, string) { return 404, `{"message":"Label does not exist"}` })
	if err := labelWriter(t, base).RemoveLabelFromIssue(context.Background(), 42, "agtk:in-review"); err != nil {
		t.Errorf("an absent label was an error: %v", err)
	}
}

func TestARefusedLabelRemovalIsAnError(t *testing.T) {
	base, _ := serveLabels(t, func(int, *http.Request) (int, string) { return 403, `{"message":"Forbidden"}` })
	err := labelWriter(t, base).RemoveLabelFromIssue(context.Background(), 42, "agtk:in-review")
	var apiErr *githubapp.Error
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusForbidden {
		t.Fatalf("a refused removal is %v", err)
	}
}

func TestARemovalNamingNoLabelOrNoIssueNeverReachesTheNetwork(t *testing.T) {
	base, srv := serveLabels(t, func(int, *http.Request) (int, string) { return 200, `{}` })
	c := labelWriter(t, base)
	ctx := context.Background()
	if err := c.RemoveLabelFromIssue(ctx, 42, " "); err == nil {
		t.Error("a removal naming no label was sent")
	}
	if err := c.RemoveLabelFromIssue(ctx, 0, "agtk:in-progress"); err == nil {
		t.Error("issue 0 was unlabelled")
	}
	if n := len(srv.recorded()); n != 0 {
		t.Errorf("%d requests were made", n)
	}
}

func TestTheFirstIssueOfARepositoryMayBeUnlabelled(t *testing.T) {
	base, srv := serveLabels(t, func(int, *http.Request) (int, string) { return 200, `[]` })
	if err := labelWriter(t, base).RemoveLabelFromIssue(context.Background(), 1, "agtk:in-review"); err != nil {
		t.Fatal(err)
	}
	if n := len(srv.recorded()); n != 1 {
		t.Errorf("%d requests were made", n)
	}
}
