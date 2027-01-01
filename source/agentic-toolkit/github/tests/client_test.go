package tests

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/github"
)

const (
	pullPath    = "/repos/acme/widgets/pulls/7"
	reviewsPath = "/repos/acme/widgets/pulls/7/reviews"
)

// exchange is one scripted request and the answer it gets.
type exchange struct {
	method string
	path   string
	status int
	body   string
	header http.Header
	// err is a transport failure, for the case where the network is what went
	// wrong rather than GitHub.
	err error
}

// scripted is the network, replaced. Each request is matched against the next
// unconsumed exchange, so a client that made a call in the wrong order or made
// one call too many fails rather than passing on a coincidence.
type scripted struct {
	t         *testing.T
	exchanges []exchange
	seen      []*http.Request
	bodies    []string
}

func (s *scripted) Do(req *http.Request) (*http.Response, error) {
	s.t.Helper()
	if len(s.seen) >= len(s.exchanges) {
		s.t.Fatalf("call %d to %s %s was not scripted", len(s.seen)+1, req.Method, req.URL.Path)
	}
	want := s.exchanges[len(s.seen)]
	body := ""
	if req.Body != nil {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			s.t.Fatal(err)
		}
		body = string(raw)
	}
	s.seen = append(s.seen, req)
	s.bodies = append(s.bodies, body)
	if want.method != req.Method || want.path != req.URL.Path {
		s.t.Fatalf("call %d was %s %s, the script expects %s %s",
			len(s.seen), req.Method, req.URL.Path, want.method, want.path)
	}
	if want.err != nil {
		return nil, want.err
	}
	header := want.header
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{
		StatusCode: want.status,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(want.body)),
	}, nil
}

// done reports that every scripted exchange was used. A client that skipped a
// call it was supposed to make is as wrong as one that made an extra.
func (s *scripted) done() {
	s.t.Helper()
	if len(s.seen) != len(s.exchanges) {
		s.t.Errorf("%d of %d scripted calls were made", len(s.seen), len(s.exchanges))
	}
}

// GitHub answers 403 to both an exhausted limit and a permission it will not
// grant. Reading the second as the first would tell somebody to wait for a
// reset that is never coming.
func TestARateLimitIsDistinguishedFromARefusal(t *testing.T) {
	reset := time.Now().Add(11 * time.Minute).Unix()
	limited := http.Header{}
	limited.Set("X-RateLimit-Remaining", "0")
	limited.Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))

	c, _ := readClient(t, exchange{method: http.MethodGet, path: pullPath, status: 403,
		body: `{"message": "API rate limit exceeded"}`, header: limited})
	_, err := c.ReadPullRequest(context.Background(), 7)
	var apiErr *github.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("a rate limit is reported as %T, want a *github.Error", err)
	}
	if !apiErr.RateLimited() {
		t.Error("an exhausted rate limit does not report itself as one")
	}
	if apiErr.RetryAfter.Unix() != reset {
		t.Errorf("the limit resets at %v, want %v", apiErr.RetryAfter.Unix(), reset)
	}

	forbidden := http.Header{}
	forbidden.Set("X-RateLimit-Remaining", "4999")
	c2, _ := readClient(t, exchange{method: http.MethodGet, path: pullPath, status: 403,
		body: `{"message": "Resource not accessible by integration"}`, header: forbidden})
	_, err = c2.ReadPullRequest(context.Background(), 7)
	if !errors.As(err, &apiErr) {
		t.Fatalf("a permission refusal is reported as %T", err)
	}
	if apiErr.RateLimited() {
		t.Error("a permission refusal reports itself as a rate limit, so a person is told to wait for a reset that never comes")
	}
}

// A secondary rate limit reports itself with Retry-After and no remaining
// count, which is the shape a burst of comments actually hits.
func TestASecondaryRateLimitIsRecognisedFromRetryAfter(t *testing.T) {
	header := http.Header{}
	header.Set("Retry-After", "60")
	c := transport(t, exchange{method: http.MethodPost, path: reviewsPath, status: 403,
		body: `{"message": "You have exceeded a secondary rate limit"}`, header: header})
	err := c.Call(context.Background(), http.MethodPost, reviewsPath, struct{}{}, nil)
	var apiErr *github.Error
	if !errors.As(err, &apiErr) || !apiErr.RateLimited() {
		t.Fatalf("a secondary rate limit is not recognised: %v", err)
	}
	if wait := time.Until(apiErr.RetryAfter); wait < 30*time.Second || wait > time.Minute {
		t.Errorf("the limit resets in %v, want about a minute", wait)
	}
}

// GitHub refuses a request with no User-Agent, and an unpinned API version is
// whatever is current. A content type is claimed only for a body that is sent.
func TestARequestCarriesItsHeaders(t *testing.T) {
	for _, tc := range []struct {
		method      string
		body        any
		contentType string
	}{
		{method: http.MethodGet},
		{method: http.MethodPost, body: struct{}{}, contentType: "application/json"},
	} {
		net := &scripted{t: t, exchanges: []exchange{{method: tc.method, path: reviewsPath, status: 200}}}
		c := github.NewTransport("acme/widgets", github.StaticToken("ghp_scripted"), github.WithHTTP(net))
		if err := c.Call(context.Background(), tc.method, reviewsPath, tc.body, nil); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]string{
			"X-GitHub-Api-Version": github.APIVersion,
			"User-Agent":           github.UserAgent,
			"Content-Type":         tc.contentType,
		} {
			if got := net.seen[0].Header.Get(name); got != want {
				t.Errorf("%s carries %s %q, want %q", tc.method, name, got, want)
			}
		}
	}
}

// A redirect the HTTP client hands back carries no answer to the request.
func TestARedirectIsARefusal(t *testing.T) {
	c := transport(t, exchange{method: http.MethodGet, path: pullPath, status: 300})
	var apiErr *github.Error
	if err := c.Call(context.Background(), http.MethodGet, pullPath, nil, nil); !errors.As(err, &apiErr) {
		t.Errorf("a 300 is reported as %v, want a *github.Error", err)
	}
}

// One comment on a line outside the diff rejects the whole review, and the
// detail naming which one is in errors[] rather than in message.
func TestA422RepeatsTheDetailThatNamesTheRefusedComment(t *testing.T) {
	c := transport(t, exchange{method: http.MethodPost, path: reviewsPath, status: 422, body: `{
			"message": "Validation Failed",
			"errors": [{"resource": "PullRequestReviewComment", "field": "line", "code": "invalid",
			            "message": "line must be part of the diff"}]
		}`})
	err := c.Call(context.Background(), http.MethodPost, reviewsPath, struct{}{}, nil)
	if err == nil {
		t.Fatal("a rejected review was reported as posted")
	}
	if !strings.Contains(err.Error(), "line must be part of the diff") {
		t.Errorf("the refusal drops the detail that names what GitHub refused: %v", err)
	}
}

func TestAnErrorBodyThatIsNotJSONIsStillReported(t *testing.T) {
	c, _ := readClient(t, exchange{method: http.MethodGet, path: pullPath, status: 502,
		body: "<html>bad gateway</html>"})
	_, err := c.ReadPullRequest(context.Background(), 7)
	if err == nil || !strings.Contains(err.Error(), "bad gateway") {
		t.Fatalf("a non-JSON refusal is not reported: %v", err)
	}
}

// A network that fails mid-post is not a refusal GitHub made, and reporting it
// as one would send somebody looking at their App's permissions.
func TestATransportFailureIsReportedAsOne(t *testing.T) {
	c := transport(t, exchange{method: http.MethodPost, path: reviewsPath, err: errors.New("connection reset by peer")})
	err := c.Call(context.Background(), http.MethodPost, reviewsPath, struct{}{}, nil)
	if err == nil {
		t.Fatal("a review that never left the machine was reported as posted")
	}
	var apiErr *github.Error
	if errors.As(err, &apiErr) {
		t.Errorf("a connection failure is reported as a refusal GitHub made: %v", err)
	}
	if !strings.Contains(err.Error(), "connection reset") {
		t.Errorf("the failure does not name what went wrong: %v", err)
	}
}

const pullBody = `{
	"number": 7, "state": "open", "title": "A change", "draft": false,
	"base": {"sha": "1111111111111111111111111111111111111111", "ref": "main"},
	"head": {"sha": "2222222222222222222222222222222222222222", "ref": "feature/x"}
}`

func TestAPullRequestIsReadWithItsCommits(t *testing.T) {
	c, net := readClient(t, exchange{method: http.MethodGet, path: pullPath, status: 200, body: pullBody})
	pr, err := c.ReadPullRequest(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	net.done()
	if pr.HeadSHA != "2222222222222222222222222222222222222222" || pr.BaseRef != "main" {
		t.Errorf("read %+v", pr)
	}
}

// GitHub numbers pull requests from 1, so the first one is read like any other.
func TestTheFirstPullRequestIsRead(t *testing.T) {
	c, net := readClient(t, exchange{method: http.MethodGet, path: "/repos/acme/widgets/pulls/1", status: 200, body: pullBody})
	if _, err := c.ReadPullRequest(context.Background(), 1); err != nil {
		t.Error(err)
	}
	net.done()
}

// A stacked pull request's base is the branch below it, so the branch the stack
// lands on is a separate field. It is empty only outside a stack: a stack whose
// base branch cannot be read fails the read.
func TestAPullRequestIsReadWithTheBranchItsStackLandsOn(t *testing.T) {
	for _, tc := range []struct {
		name    string
		stack   string
		want    string
		number  int
		refused bool
	}{
		{name: "no stack key"},
		{name: "null stack", stack: `"stack": null`},
		{name: "stack with a base ref",
			stack:  `"stack": {"number": 3, "position": 2, "size": 2, "base": {"ref": "trunk", "sha": null}}`,
			want:   "trunk",
			number: 3},
		{name: "stack without a base ref",
			stack:   `"stack": {"number": 3, "position": 2, "size": 2, "base": {"sha": null}}`,
			refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := pullBody
			if tc.stack != "" {
				body = strings.TrimSuffix(pullBody, "}") + ", " + tc.stack + "}"
			}
			c, net := readClient(t, exchange{method: http.MethodGet, path: pullPath, status: 200, body: body})
			pr, err := c.ReadPullRequest(context.Background(), 7)
			net.done()
			if tc.refused {
				if err == nil {
					t.Fatalf("a stack with no base branch was accepted: %+v", pr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if pr.StackBaseRef != tc.want || pr.StackNumber != tc.number {
				t.Errorf("stack read as %d on %q, want %d on %q", pr.StackNumber, pr.StackBaseRef, tc.number, tc.want)
			}
		})
	}
}

func TestAMergedPullRequestIsReadAsMerged(t *testing.T) {
	body := strings.TrimSuffix(pullBody, "}") + `, "merged": true}`
	c, _ := readClient(t, exchange{method: http.MethodGet, path: pullPath, status: 200, body: body})
	pr, err := c.ReadPullRequest(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if !pr.Merged {
		t.Errorf("read %+v", pr)
	}
}

const stackPath = "/repos/acme/widgets/stacks/3"

func TestAStackIsReadFromTheBottomUp(t *testing.T) {
	c, net := readClient(t, exchange{method: http.MethodGet, path: stackPath, status: 200,
		body: `{"number": 3, "open": true, "base": {"ref": "trunk"}, "pull_requests": [
			{"number": 7, "state": "closed", "merged_at": "2026-01-02T03:04:05Z", "head": {"ref": "lower"}},
			{"number": 8, "state": "open", "merged_at": null, "head": {"ref": "upper"}}]}`})
	got, err := c.ReadStack(context.Background(), 3)
	if err != nil {
		t.Fatal(err)
	}
	net.done()
	want := github.Stack{Number: 3, BaseRef: "trunk", Open: true, PullRequests: []github.StackedPullRequest{
		{Number: 7, State: "closed", Merged: true, HeadRef: "lower"},
		{Number: 8, State: "open", HeadRef: "upper"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("read %+v, want %+v", got, want)
	}
}

// GitHub numbers stacks from 1, so the first one is read like any other.
func TestTheFirstStackIsRead(t *testing.T) {
	c, net := readClient(t, exchange{method: http.MethodGet, path: "/repos/acme/widgets/stacks/1", status: 200,
		body: `{"number": 1, "base": {"ref": "trunk"}, "pull_requests": [{"number": 7, "head": {"ref": "lower"}}]}`})
	if got, err := c.ReadStack(context.Background(), 1); err != nil || got.Number != 1 {
		t.Errorf("read %+v, %v", got, err)
	}
	net.done()
}

func TestAMalformedStackIsRefused(t *testing.T) {
	const pulls = `"pull_requests": [{"number": 7, "head": {"ref": "lower"}}]`
	for name, body := range map[string]string{
		"no number":         `{"base": {"ref": "trunk"}, ` + pulls + `}`,
		"no base ref":       `{"number": 3, "base": {}, ` + pulls + `}`,
		"no pull requests":  `{"number": 3, "base": {"ref": "trunk"}}`,
		"unnumbered pull":   `{"number": 3, "base": {"ref": "trunk"}, "pull_requests": [{"head": {"ref": "lower"}}]}`,
		"pull with no head": `{"number": 3, "base": {"ref": "trunk"}, "pull_requests": [{"number": 7}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := readClient(t, exchange{method: http.MethodGet, path: stackPath, status: 200, body: body})
			if got, err := c.ReadStack(context.Background(), 3); err == nil {
				t.Errorf("accepted as %+v", got)
			}
		})
	}
}

func TestAPullRequestThatDoesNotExistIsNamed(t *testing.T) {
	c, _ := readClient(t, exchange{method: http.MethodGet, path: pullPath, status: 404, body: `{"message": "Not Found"}`})
	_, err := c.ReadPullRequest(context.Background(), 7)
	if err == nil || !strings.Contains(err.Error(), "no pull request 7") {
		t.Fatalf("a missing pull request is reported as %v", err)
	}
}

// A pull request with no head commit is one no review could be bound to, and
// a review that is not bound to a commit cannot be evidence that a commit was
// reviewed.
func TestAPullRequestWithNoHeadCommitIsRefused(t *testing.T) {
	c, _ := readClient(t, exchange{method: http.MethodGet, path: pullPath, status: 200, body: `{"number": 7}`})
	if _, err := c.ReadPullRequest(context.Background(), 7); err == nil {
		t.Fatal("a pull request with no head commit was accepted")
	}
}

func TestAPullRequestNumberBelowOneNeverReachesTheNetwork(t *testing.T) {
	c, net := readClient(t)
	if _, err := c.ReadPullRequest(context.Background(), 0); err == nil {
		t.Fatal("0 was accepted as a pull request number")
	}
	net.done()
}

// readClient builds a ReadClient scripted against exchanges and nothing else.
func readClient(t *testing.T, exchanges ...exchange) (*github.ReadClient, *scripted) {
	t.Helper()
	net := &scripted{t: t, exchanges: exchanges}
	return github.NewReadClient("acme/widgets", github.StaticToken("ghp_scripted"),
		github.WithHTTP(net), github.WithBaseURL("https://api.test")), net
}

// transport builds a Transport scripted against exchanges.
func transport(t *testing.T, exchanges ...exchange) *github.Transport {
	t.Helper()
	return github.NewTransport("acme/widgets", github.StaticToken("ghp_scripted"),
		github.WithHTTP(&scripted{t: t, exchanges: exchanges}), github.WithBaseURL("https://api.test"))
}

// appLogin is the login a viewerReader is told is the viewer's.
const appLogin = "agtk-code-review[bot]"

// viewerReader reads through a Transport as the App's own client does, with the
// ByViewer values GitHub gives.
type viewerReader struct{ t *github.Transport }

func (v viewerReader) login(context.Context) (string, error) { return appLogin, nil }

func (v viewerReader) ReadReviewThreads(ctx context.Context, number int) ([]github.ReviewThread, error) {
	return github.ReviewThreadsAsViewer(ctx, v.t, v.login, number)
}

func (v viewerReader) ReadAnsweredThreads(ctx context.Context, number int) ([]github.AnsweredThread, error) {
	return github.AnsweredThreadsAsViewer(ctx, v.t, v.login, number)
}

func (v viewerReader) ReadSubmittedReviews(ctx context.Context, number int) ([]github.SubmittedReview, error) {
	return github.SubmittedReviewsAsViewer(ctx, v.t, v.login, number)
}

// client builds a viewerReader scripted against exchanges.
func client(t *testing.T, exchanges ...exchange) (viewerReader, *scripted) {
	t.Helper()
	net := &scripted{t: t, exchanges: exchanges}
	return viewerReader{github.NewTransport("acme/widgets", github.StaticToken("ghp_scripted"),
		github.WithHTTP(net), github.WithBaseURL("https://api.test"))}, net
}

// A login that cannot be read fails the read over REST: an empty one would make
// every comment read as somebody else's.
func TestAViewerLoginThatCannotBeReadFailsEveryReadOverREST(t *testing.T) {
	refused := errors.New("no login")
	login := func(context.Context) (string, error) { return "", refused }
	threads := exchange{method: http.MethodGet, path: ccrThreadsPath, status: 200, body: `[]`}
	comments := exchange{method: http.MethodGet, path: prCommentsPath, status: 200, body: `[]`}
	ctx := context.Background()
	if _, err := github.ReviewThreadsAsViewer(ctx, transport(t, blockedByProxy(), threads, comments), login, 7); !errors.Is(err, refused) {
		t.Errorf("the review threads were read with %v", err)
	}
	if _, err := github.AnsweredThreadsAsViewer(ctx, transport(t, blockedByProxy(), threads, comments), login, 7); !errors.Is(err, refused) {
		t.Errorf("the answered threads were read with %v", err)
	}
	if _, err := github.SubmittedReviewsAsViewer(ctx, transport(t, blockedByProxy()), login, 7); !errors.Is(err, refused) {
		t.Errorf("the submitted reviews were read with %v", err)
	}
}

// A source is asked before every request, so a token that expires is replaced,
// and one that fails or answers no token sends nothing.
func TestTheTokenSourceIsAskedBeforeEachRequest(t *testing.T) {
	refused := errors.New("no token today")
	tokens := []string{"one", "two", ""}
	source := func(context.Context) (string, error) {
		if len(tokens) == 0 {
			return "", refused
		}
		token := tokens[0]
		tokens = tokens[1:]
		return token, nil
	}
	pull := exchange{method: http.MethodGet, path: pullPath, status: 200, body: pullBody}
	net := &scripted{t: t, exchanges: []exchange{pull, pull}}
	c := github.NewReadClient("acme/widgets", source, github.WithHTTP(net))
	for range 2 {
		if _, err := c.ReadPullRequest(context.Background(), 7); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []string{"Bearer one", "Bearer two"} {
		if got := net.seen[i].Header.Get("Authorization"); got != want {
			t.Errorf("request %d carries %q, want %q", i+1, got, want)
		}
	}
	if _, err := c.ReadPullRequest(context.Background(), 7); err == nil {
		t.Error("a request was made with no token")
	}
	if _, err := c.ReadPullRequest(context.Background(), 7); !errors.Is(err, refused) {
		t.Errorf("the source's failure read as %v", err)
	}
	net.done()
}

// A blank token, or one that is only whitespace, is not a token to read with.
func TestAClientMakesNoRequestWithAnEmptyToken(t *testing.T) {
	for _, token := range []string{"", "   ", "\n"} {
		net := &scripted{t: t}
		if _, err := github.NewReadClient("acme/widgets", github.StaticToken(token), github.WithHTTP(net)).ReadViewer(context.Background()); err == nil {
			t.Errorf("token %q read GitHub", token)
		}
		if err := github.NewLabelClient("acme/widgets", github.StaticToken(token), github.WithHTTP(net)).DeleteLabel(context.Background(), "x"); err == nil {
			t.Errorf("token %q deleted a label", token)
		}
	}
}

// ByViewer means the App's installation wrote the comment or review. A
// ReadClient's viewer is whoever owns its token, never the App, so every
// thread and review it reads back must read as somebody else's regardless of
// what GitHub itself reports.
func TestAReadClientClearsByViewerOnThreadsAndReviews(t *testing.T) {
	threads, net := readClient(t, query(threadsPage(
		threadNodeAuthors("a.go", false, false, true, "looks like the app", `{"login":"agtk-code-review[bot]"}`, `{"login":"agtk-code-review[bot]"}`), false, "")))
	got, err := threads.ReadReviewThreads(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	net.done()
	if len(got) != 1 || got[0].ByViewer {
		t.Errorf("a token client read a thread as ByViewer: %+v", got)
	}
	// The root and latest authors are logins, not claims about the App: they
	// are kept as GitHub reports them, and the App's own login there does not
	// set ByViewer.
	if len(got) == 1 && (got[0].LastAuthor != "agtk-code-review[bot]" || got[0].RootAuthor != "agtk-code-review[bot]") {
		t.Errorf("a token client dropped the root or latest comment's author: %+v", got[0])
	}

	page := `{"data":{"repository":{"pullRequest":{"reviews":{` +
		`"pageInfo":{"hasNextPage":false,"endCursor":""},"nodes":[` +
		`{"body":"looks like the app","commit":{"oid":"abc"},"viewerDidAuthor":true}` +
		`]}}}}}`
	reviews, net2 := readClient(t, query(page))
	gotReviews, err := reviews.ReadSubmittedReviews(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	net2.done()
	if len(gotReviews) != 1 || gotReviews[0].ByViewer {
		t.Errorf("a token client read a review as ByViewer: %+v", gotReviews)
	}
}

// A ReadClient's methods pass a transport failure through rather than hiding
// it behind an empty result the caller would read as "no threads" or "no
// reviews".
func TestAReadClientPassesThroughAReadFailure(t *testing.T) {
	threads, net := readClient(t, exchange{method: http.MethodPost, path: graphqlPath,
		err: errors.New("connection reset by peer")})
	if _, err := threads.ReadReviewThreads(context.Background(), 7); err == nil {
		t.Fatal("a transport failure reading threads was swallowed")
	}
	net.done()

	reviews, net2 := readClient(t, exchange{method: http.MethodPost, path: graphqlPath,
		err: errors.New("connection reset by peer")})
	if _, err := reviews.ReadSubmittedReviews(context.Background(), 7); err == nil {
		t.Fatal("a transport failure reading reviews was swallowed")
	}
	net2.done()
}
