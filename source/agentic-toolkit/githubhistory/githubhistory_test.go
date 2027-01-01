package githubhistory

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
)

var (
	one  = strings.Repeat("1", 40)
	two  = strings.Repeat("2", 40)
	gone = strings.Repeat("9", 40)
)

const (
	ledgerAt = "contents/loops/feat/x/pr.json?ref=agtk-state"
	headAt   = "git/ref/heads/feat/x"
	pullAt   = "git/ref/pull/7/head"
)

// reply is what GitHub answers one request with.
type reply struct {
	status int
	body   string
}

// answers is GitHub answering each path under the repository with its reply, and 404,
// as it does for everything in a repository the token cannot read, to any other.
type answers struct {
	replies map[string]reply
	asked   []string
}

func (a *answers) Do(req *http.Request) (*http.Response, error) {
	at := strings.TrimPrefix(req.URL.RequestURI(), "/repos/o/r/")
	a.asked = append(a.asked, at)
	got, ok := a.replies[at]
	if !ok {
		got = reply{404, `{"message":"Not Found"}`}
	}
	return &http.Response{StatusCode: got.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(got.body))}, nil
}

func (a *answers) client() *github.ReadClient {
	return github.NewReadClient("o/r", github.StaticToken("t"), github.WithHTTP(a))
}

func ref(sha string) reply { return reply{200, `{"object":{"sha":"` + sha + `"}}`} }

// ancestry is the request that asks whether a is in the history of b.
func ancestry(a, b string) string { return "compare/" + a + "..." + b + "?per_page=100&page=2" }

func compared(status string) reply { return reply{200, `{"status":"` + status + `"}`} }

// passedAt is a ledger whose one pass was recorded at head.
func passedAt(head string) reply {
	return reply{200, fmt.Sprintf(`{"version":1,"phase":"pr","branch":"feat/x","max":5,"unreliable":null,"open":null,"entries":[],
		"steps":[{"step":"pass","pass":1,"head_before":%[1]q,"head_after":%[1]q,"commits":[],"unfixed":[]}]}`, head)}
}

var unknown = reply{422, `{"message":"No commit found for SHA"}`}

// Only a ledger that was read, at the head it reviewed, is clean.
func TestAPhaseIsCleanOnlyAtTheHeadItsLedgerReviewed(t *testing.T) {
	pr := github.PullRequest{Number: 7, HeadRef: "feat/x"}
	fork := pr
	fork.Fork = true
	reviewed := map[string]reply{ledgerAt: passedAt(one), headAt: ref(one), ancestry(one, one): compared("identical"), "commits/" + one: {200, one}}
	for _, c := range []struct {
		name               string
		pr                 github.PullRequest
		change             map[string]reply
		next, ledger, head string
	}{
		{"the reviewed head", pr, nil, "clean", "", one},
		{"a commit after the reviewed head", pr, map[string]reply{headAt: ref(two), ancestry(one, two): compared("ahead")}, "review", "", two},
		{"no ledger", pr, map[string]reply{ledgerAt: {404, `{"message":"Not Found"}`}}, "review", "absent", one},
		{"an empty ledger", pr, map[string]reply{ledgerAt: {200, ""}}, "review", "lost", one},
		{"an unreadable ledger", pr, map[string]reply{ledgerAt: {200, `{"version":1}`}}, "review", "lost", one},
		{"a rewritten branch", pr, map[string]reply{headAt: ref(two), ancestry(one, two): compared("diverged")}, "review", "lost", two},
		{"a ledger of a commit GitHub does not hold", pr, map[string]reply{ledgerAt: passedAt(gone), "commits/" + gone: unknown}, "review", "lost", one},
		{"a fork whose branch has the name of a reviewed one", fork, nil, "review", "absent", ""},
		{"a ledger that cannot be read", pr, map[string]reply{ledgerAt: {500, ""}}, "", "", ""},
		{"a ledger the token may not read", pr, map[string]reply{ledgerAt: {403, ""}}, "", "", ""},
		{"no branch", pr, map[string]reply{headAt: {404, ""}}, "", "", ""},
		{"no ledger and no access", pr, map[string]reply{ledgerAt: {404, ""}, headAt: {404, ""}}, "", "", ""},
		{"a comparison that failed", pr, map[string]reply{ancestry(one, one): {500, ""}}, "", "", ""},
		{"access lost after the head", pr, map[string]reply{ancestry(one, one): {404, ""}, "commits/" + one: {404, ""}}, "", "", ""},
		{"commits that cannot be listed", pr, map[string]reply{ledgerAt: {200, strings.Replace(passedAt(one).body, `"max":5`, `"max":1`, 1)},
			headAt: ref(two), ancestry(one, two): compared("ahead"),
			"compare/" + one + "..." + two + "?per_page=100&page=1": {200, `{"total_commits":2,"commits":[]}`}}, "", "", ""},
	} {
		if c.change == nil {
			c.change = map[string]reply{}
		}
		for at, r := range reviewed {
			if _, ok := c.change[at]; !ok {
				c.change[at] = r
			}
		}
		a := &answers{replies: c.change}
		state, head, err := Status(context.Background(), a.client(), c.pr)
		if (err != nil) != (c.next == "") || head != c.head || ledgerdoc.AsString(state["next"]) != c.next || ledgerdoc.AsString(state["ledger_state"]) != c.ledger {
			t.Errorf("%s: %v at %q, %v; want %q, ledger %q, at %q", c.name, state, head, err, c.next, c.ledger, c.head)
		}
		if c.pr.Fork && len(a.asked) > 0 {
			t.Errorf("%s: asked for %v", c.name, a.asked)
		}
	}
}

// A head read before the ledger can be older than a commit the ledger names.
func TestTheLedgerIsReadBeforeTheHeadAndTheHeadOnce(t *testing.T) {
	a := &answers{replies: map[string]reply{ledgerAt: passedAt(one), headAt: ref(one), ancestry(one, one): compared("identical")}}
	if _, _, err := Status(context.Background(), a.client(), github.PullRequest{HeadRef: "feat/x"}); err != nil {
		t.Fatal(err)
	}
	if want := []string{ledgerAt, headAt, ancestry(one, one)}; !slices.Equal(a.asked, want) {
		t.Errorf("asked for\n%v\nwant\n%v", a.asked, want)
	}
}

// What is missing is an answer only while the repository can be read.
func TestWhatIsMissingIsToldFromARepositoryNobodyCanRead(t *testing.T) {
	for _, status := range []int{404, 422} {
		missing := map[string]reply{"commits/" + gone: {status, `{"message":"no"}`}, headAt: ref(one), "commits/" + one: {200, one}}
		hidden := map[string]reply{headAt: ref(one)}
		for name, ask := range map[string]func(h *History) (any, error){
			"IsAncestor":      func(h *History) (any, error) { held, err := h.IsAncestor(one, gone); return held, err },
			"ResolveCommit":   func(h *History) (any, error) { sha, err := h.ResolveCommit(gone); return sha != "", err },
			"PullRequestHead": func(h *History) (any, error) { sha, err := h.PullRequestHead(7); return sha != "", err },
		} {
			if got, err := ask(New(context.Background(), (&answers{replies: missing}).client(), "feat/x")); got != false || err != nil {
				t.Errorf("%s of what is missing gave %v, %v", name, got, err)
			}
			if got, err := ask(New(context.Background(), (&answers{replies: hidden}).client(), "feat/x")); got != false || !errors.Is(err, github.ErrNotFound) {
				t.Errorf("%s in a repository nobody can read gave %v, %v", name, got, err)
			}
		}
	}
	a := &answers{replies: map[string]reply{pullAt: ref(two)}}
	if got, err := New(context.Background(), a.client(), "feat/x").PullRequestHead(7); got != two || err != nil {
		t.Errorf("pull request 7 is at %q, %v", got, err)
	}
}

// Two commits GitHub holds and would not compare are no answer.
func TestAComparisonRefusedOfCommitsGitHubHoldsIsAnError(t *testing.T) {
	a := &answers{replies: map[string]reply{headAt: ref(one), "commits/" + one: {200, one}, "commits/" + two: {200, two}}}
	if held, err := New(context.Background(), a.client(), "feat/x").IsAncestor(one, two); held || err == nil {
		t.Errorf("IsAncestor = %v, %v; want an error", held, err)
	}
}

// A branch GitHub does not have is at no commit.
func TestABranchThatCannotBeReadHasNoHead(t *testing.T) {
	if head, err := New(context.Background(), (&answers{}).client(), "feat/x").Head(); head != "" || !errors.Is(err, github.ErrNotFound) {
		t.Errorf("the head is %q, %v; want none and not found", head, err)
	}
}
