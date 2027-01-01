package tests

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"
)

var (
	shaA = strings.Repeat("a", 40)
	shaB = strings.Repeat("b", 40)
)

const commitsPath = "/repos/acme/widgets/commits/"

func comparePath() string { return "/repos/acme/widgets/compare/" + shaA + "..." + shaB }

// numbered is the id of the nth commit of a made-up history.
func numbered(n int) string { return fmt.Sprintf("%040x", n) }

// comparedPage is a page of a comparison that counts total commits and lists those from
// first up to last, in front of the changed files more holds.
func comparedPage(total, first, last int, more string) string {
	var commits []string
	for n := first; n <= last; n++ {
		commits = append(commits, `{"sha":"`+numbered(n)+`"}`)
	}
	return fmt.Sprintf(`{"status":"ahead","total_commits":%d,"commits":[%s],"files":[{"patch":"%s"}]}`, total, strings.Join(commits, ","), more)
}

func TestARefIsReadByItsFullName(t *testing.T) {
	c, net := readClient(t, get("/repos/acme/widgets/git/ref/heads/feat/a#1?%", 200, `{"object":{"sha":"`+shaA+`"}}`))
	if got, err := c.ReadRef(context.Background(), "refs/heads/feat/a#1?%"); got != shaA || err != nil {
		t.Errorf("the ref is at %q, %v", got, err)
	}
	if got := net.seen[0].URL.RequestURI(); got != "/repos/acme/widgets/git/ref/heads/feat/a%231%3F%25" {
		t.Errorf("asked for %s", got)
	}
	for body, status := range map[string]int{`{"message":"Not Found"}`: 404, `{"message":"no"}`: 500, `{}`: 200, `[]`: 200} {
		c, _ := readClient(t, get("/repos/acme/widgets/git/ref/heads/x", status, body))
		if got, err := c.ReadRef(context.Background(), "refs/heads/x"); got != "" || err == nil || errors.Is(err, github.ErrNotFound) != (status == 404) {
			t.Errorf("a %d %s gave %q, %v", status, body, got, err)
		}
	}
}

func TestOnlyACommitGitHubDoesNotHoldReadsAsNotFound(t *testing.T) {
	c, net := readClient(t, get(commitsPath+shaA, 200, shaA))
	if got, err := c.ReadCommitID(context.Background(), shaA); got != shaA || err != nil {
		t.Errorf("the commit is %q, %v", got, err)
	}
	if got := net.seen[0].Header.Get("Accept"); got != "application/vnd.github.sha" {
		t.Errorf("asked for %q, which holds the commit's changes", got)
	}
	for _, r := range []struct {
		status  int
		body    string
		missing bool
	}{{422, `{"message":"No commit found for SHA"}`, true}, {404, `{"message":"Not Found"}`, true}, {403, `{}`, false}, {500, `{}`, false}, {200, "", false}, {200, shaB, false}} {
		c, _ := readClient(t, get(commitsPath+shaA, r.status, r.body))
		if got, err := c.ReadCommitID(context.Background(), shaA); got != "" || err == nil || errors.Is(err, github.ErrNotFound) != r.missing {
			t.Errorf("a %d %q gave %q, %v", r.status, r.body, got, err)
		}
	}
}

func TestACommitIsAnAncestorOnlyOfWhatIsAheadOfIt(t *testing.T) {
	for _, r := range []struct {
		status        int
		body          string
		held, answers bool
	}{
		{200, `{"status":"ahead"}`, true, true},
		{200, `{"status":"identical"}`, true, true},
		{200, `{"status":"behind"}`, false, true},
		{200, `{"status":"diverged"}`, false, true},
		{404, `{"message":"No common ancestor between a and b."}`, false, true},
		{404, `{"message":"Not Found"}`, false, false},
		{500, `{"message":"No common ancestor"}`, false, false},
		{200, `{}`, false, false},
		{200, `{"status":"ahead"`, false, false},
	} {
		c, _ := readClient(t, get(comparePath(), r.status, r.body))
		if held, err := c.ReadIsAncestor(context.Background(), shaA, shaB); held != r.held || (err == nil) != r.answers {
			t.Errorf("a %d %s gave %v, %v", r.status, r.body, held, err)
		}
	}
}

// The first page is larger than any other JSON answer that is read.
func TestTheCommitsBetweenTwoAreReadToTheirCount(t *testing.T) {
	c, net := readClient(t,
		get(comparePath(), 200, comparedPage(150, 1, 100, strings.Repeat("x", 2<<20))),
		get(comparePath(), 200, comparedPage(150, 101, 150, "")))
	got, err := c.ReadCommitsBetween(context.Background(), shaA, shaB)
	if err != nil {
		t.Fatal(err)
	}
	net.done()
	var want []string
	for n := 1; n <= 150; n++ {
		want = append(want, numbered(n))
	}
	if !slices.Equal(got, want) {
		t.Errorf("read %d commits, want the %d in order", len(got), len(want))
	}
	for i, req := range net.seen {
		if want := fmt.Sprintf("per_page=100&page=%d", i+1); req.URL.RawQuery != want {
			t.Errorf("read %d asked for %s, want %s", i, req.URL.RawQuery, want)
		}
	}

	c, _ = readClient(t, get(comparePath(), 200, comparedPage(0, 1, 0, "")))
	if got, err := c.ReadCommitsBetween(context.Background(), shaA, shaB); len(got) != 0 || err != nil {
		t.Errorf("no commits read as %v, %v", got, err)
	}
}

func TestAListOfCommitsThatIsNotWholeIsAnError(t *testing.T) {
	endless := make([]exchange, 40)
	for i := range endless {
		endless[i] = get(comparePath(), 200, comparedPage(41, i+1, i+1, ""))
	}
	for name, pages := range map[string][]exchange{
		"an empty page before the count": {get(comparePath(), 200, comparedPage(3, 1, 2, "")), get(comparePath(), 200, comparedPage(3, 1, 0, ""))},
		"a failed second page":           {get(comparePath(), 200, comparedPage(3, 1, 2, "")), get(comparePath(), 500, `{}`)},
		"a page given twice":             {get(comparePath(), 200, comparedPage(4, 1, 2, "")), get(comparePath(), 200, comparedPage(4, 1, 2, ""))},
		"more than the count":            {get(comparePath(), 200, comparedPage(1, 1, 2, ""))},
		"no count":                       {get(comparePath(), 200, `{"status":"ahead","commits":[]}`)},
		"a commit with no id":            {get(comparePath(), 200, `{"total_commits":1,"commits":[{}]}`)},
		"an answer cut short":            {get(comparePath(), 200, comparedPage(1, 1, 1, "")[:60])},
		"more pages than are read":       endless,
	} {
		c, net := readClient(t, pages...)
		if got, err := c.ReadCommitsBetween(context.Background(), shaA, shaB); got != nil || err == nil {
			t.Errorf("%s gave %d commits, %v", name, len(got), err)
		}
		net.done()
	}
}

// Anything else GitHub would resolve when the request lands, to a commit nobody named.
func TestOnlyAFullCommitIDReachesAPath(t *testing.T) {
	c, _ := readClient(t)
	for _, bad := range []string{"", "main", shaA[:12], "../../other", shaA + "?x=1"} {
		if got, err := c.ReadCommitID(context.Background(), bad); got != "" || err == nil {
			t.Errorf("%q was read as commit %q, %v", bad, got, err)
		}
		for _, pair := range [][2]string{{bad, shaB}, {shaA, bad}} {
			if _, err := c.ReadIsAncestor(context.Background(), pair[0], pair[1]); err == nil {
				t.Errorf("%q was compared", bad)
			}
			if _, err := c.ReadCommitsBetween(context.Background(), pair[0], pair[1]); err == nil {
				t.Errorf("the commits of %q were read", bad)
			}
		}
	}
}
