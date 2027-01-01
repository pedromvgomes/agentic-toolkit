package reviewloop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/githubhistory"
	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
	"go.pedromvgomes.dev/agentic-toolkit/reviewloop"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

// twoSources is one history kept twice: in the repository r, which holds every commit
// ever made and publishes to a remote, and in a fake GitHub, which computes its answers
// from the commits' parents and asks git nothing.
type twoSources struct {
	*repo
	remote string
	tree   string
	hub    *fakeGitHub
}

func newTwoSources(t *testing.T) *twoSources {
	r := newRepo(t)
	w := &twoSources{repo: r, remote: r.share(), tree: r.git("rev-parse", "HEAD^{tree}")}
	w.hub = &fakeGitHub{order: []string{r.head()}, parents: map[string][]string{r.head(): nil}, refs: map[string]string{}}
	w.publish(r.head())
	return w
}

// commitOn makes a commit on parents, each a second younger than the one before it, so
// git lists them in the order they were made.
func (w *twoSources) commitOn(parents ...string) string {
	w.t.Helper()
	n := len(w.hub.order)
	date := strconv.Itoa(4_000_000_000+n) + " +0000"
	w.t.Setenv("GIT_AUTHOR_DATE", date)
	w.t.Setenv("GIT_COMMITTER_DATE", date)
	args := []string{"commit-tree", w.tree, "-m", strconv.Itoa(n)}
	for _, p := range parents {
		args = append(args, "-p", p)
	}
	sha := w.git(args...)
	w.hub.order, w.hub.parents[sha] = append(w.hub.order, sha), parents
	return sha
}

// publish moves the branch, and the head of its pull request 7, to sha.
func (w *twoSources) publish(sha string) {
	w.t.Helper()
	for _, ref := range []string{"heads/feat", "pull/7/head"} {
		w.git("push", "--quiet", "--force", "origin", sha+":refs/"+ref)
		w.hub.refs[ref] = sha
	}
}

// keep saves ledger as the state every clone and GitHub read.
func (w *twoSources) keep(ledger string) {
	w.t.Helper()
	w.putState(ledger)
	w.hub.ledger = &ledger
}

// fakeGitHub is the repository o/r as GitHub answers of it. It holds every commit that
// was ever published, those a force push took off their branch included.
type fakeGitHub struct {
	order   []string
	parents map[string][]string
	refs    map[string]string
	ledger  *string
	// unknown is what GitHub answers of a commit it does not hold.
	unknown int
}

func (g *fakeGitHub) Do(req *http.Request) (*http.Response, error) {
	res := httptest.NewRecorder()
	g.answer(res, req)
	return res.Result(), nil
}

func (g *fakeGitHub) answer(w http.ResponseWriter, req *http.Request) {
	refuse := func(status int, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(obj{"message": message})
	}
	what, name, _ := strings.Cut(strings.TrimPrefix(req.URL.Path, "/repos/o/r/"), "/")
	switch what {
	case "contents":
		if g.ledger == nil || name != "loops/feat/pr.json" || req.URL.Query().Get("ref") != "agtk-state" {
			refuse(404, "Not Found")
			return
		}
		_, _ = fmt.Fprint(w, *g.ledger)
	case "git":
		sha, ok := g.refs[strings.TrimPrefix(name, "ref/")]
		if !ok {
			refuse(404, "Not Found")
			return
		}
		_ = json.NewEncoder(w).Encode(obj{"object": obj{"sha": sha, "type": "commit"}})
	case "commits":
		if !slices.Contains(g.order, name) {
			refuse(g.unknown, "No commit found for SHA: "+name)
			return
		}
		_, _ = fmt.Fprint(w, name)
	case "compare":
		a, b, _ := strings.Cut(name, "...")
		if !slices.Contains(g.order, a) || !slices.Contains(g.order, b) {
			refuse(404, "Not Found")
			return
		}
		if !g.related(a, b) {
			refuse(404, "No common ancestor between "+a+" and "+b+".")
			return
		}
		_ = json.NewEncoder(w).Encode(g.compare(a, b, req))
	default:
		refuse(500, "the fake does not serve "+req.URL.Path)
	}
}

func (g *fakeGitHub) related(a, b string) bool {
	of := g.history(a)
	return slices.ContainsFunc(g.history(b), func(sha string) bool { return slices.Contains(of, sha) })
}

// compare is a page of at most 250 commits, the first with a changed file whose patch
// alone is more than a JSON answer may hold anywhere else.
func (g *fakeGitHub) compare(a, b string, req *http.Request) obj {
	before, after := g.history(a), g.history(b)
	ahead := slices.DeleteFunc(slices.Clone(after), func(sha string) bool { return slices.Contains(before, sha) })
	behind := slices.DeleteFunc(slices.Clone(before), func(sha string) bool { return slices.Contains(after, sha) })
	status := "identical"
	switch {
	case len(ahead) > 0 && len(behind) > 0:
		status = "diverged"
	case len(ahead) > 0:
		status = "ahead"
	case len(behind) > 0:
		status = "behind"
	}
	number := func(key string, unset int) int {
		if n, err := strconv.Atoi(req.URL.Query().Get(key)); err == nil {
			return n
		}
		return unset
	}
	size, page := min(number("per_page", 250), 250), number("page", 1)
	from := min((page-1)*size, len(ahead))
	commits := []any{}
	for _, sha := range ahead[from:min(from+size, len(ahead))] {
		commits = append(commits, obj{"sha": sha})
	}
	out := obj{"status": status, "total_commits": len(ahead), "commits": commits}
	if page == 1 {
		out["files"] = []any{obj{"filename": "a.go", "patch": strings.Repeat("x", 1<<20)}}
	}
	return out
}

// history is sha and every commit it descends from, in the order they were made.
func (g *fakeGitHub) history(sha string) []string {
	in := map[string]bool{sha: true}
	var out []string
	for _, c := range slices.Backward(g.order) {
		if in[c] {
			out = append(out, c)
			for _, p := range g.parents[c] {
				in[p] = true
			}
		}
	}
	slices.Reverse(out)
	return out
}

func (g *fakeGitHub) client() *github.ReadClient {
	return github.NewReadClient("o/r", github.StaticToken("t"), github.WithHTTP(g))
}

// kept is a ledger of feat whose one pass was recorded at head, with more's keys.
func kept(t *testing.T, head string, more obj) string {
	t.Helper()
	doc := obj{"version": 1, "phase": "pr", "branch": "feat", "max": 5, "unreliable": nil, "open": nil, "entries": []any{},
		"steps": []any{obj{"step": "pass", "pass": 1, "head_before": head, "head_after": head, "commits": []any{}, "unfixed": []any{}}}}
	for k, v := range more {
		doc[k] = v
	}
	body, err := reviewloop.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// openedAt is a second pass open at start, with a rejected report of each of reports.
func openedAt(start string, reports ...string) obj {
	open := obj{"step": "pass", "pass": 2, "head": start, "review_base": nil}
	var violations []any
	for _, head := range reports {
		violations = append(violations, obj{"at": "then", "head": head, "errors": []any{"wrong"}})
	}
	if violations != nil {
		open["violations"] = violations
	}
	return obj{"open": open}
}

// A clone and GitHub give one account of every history: the clone that made the commits
// and still holds those a force push took off the branch, one made since that does not,
// and GitHub, whichever way it refuses a commit it does not hold.
func TestAClonesHistoryAndGitHubsGiveTheSameState(t *testing.T) {
	nobodys := strings.Repeat("1", 40)
	stopped := obj{"answers": []any{obj{"question": "q", "option": AnswerStop, "by": "o", "at": "t", "passes": 1, "url": "https://github.com/o/r/pull/7#r1"}}}
	for _, c := range []struct {
		name string
		// make builds the history from its first commit.
		make         func(w *twoSources, root string)
		next, ledger string
		// missing and unreviewed are how many commits the state names as such.
		missing, unreviewed int
	}{
		{"no ledger", func(w *twoSources, root string) {}, "review", "absent", 0, 0},
		{"a removed ledger", func(w *twoSources, root string) {
			w.keep(kept(t, root, nil))
			empty := w.git("commit-tree", w.git("hash-object", "-w", "-t", "tree", "/dev/null"), "-m", "empty")
			w.git("push", "--quiet", "--force", "origin", empty+":refs/heads/agtk-state")
			w.hub.ledger = nil
		}, "review", "absent", 0, 0},
		{"an empty ledger", func(w *twoSources, root string) { w.keep("") }, "review", "lost", 0, 0},
		{"an unreadable ledger", func(w *twoSources, root string) { w.keep("{") }, "review", "lost", 0, 0},
		{"the reviewed head", func(w *twoSources, root string) { w.keep(kept(t, root, nil)) }, "clean", "", 0, 0},
		{"a commit after the reviewed head", func(w *twoSources, root string) {
			w.keep(kept(t, root, nil))
			w.publish(w.commitOn(root))
		}, "review", "", 0, 0},
		{"a merge after the reviewed head, at the cap", func(w *twoSources, root string) {
			left, right := w.commitOn(root), w.commitOn(root)
			w.keep(kept(t, left, obj{"max": 1}))
			w.publish(w.commitOn(left, right))
		}, "capped", "", 0, 2},
		{"more commits after the reviewed head than one answer lists, at the cap", func(w *twoSources, root string) {
			w.keep(kept(t, root, obj{"max": 1}))
			head := root
			for range 260 {
				head = w.commitOn(head)
			}
			w.publish(head)
		}, "capped", "", 0, 260},
		{"a reviewed head that was reworded", func(w *twoSources, root string) {
			reviewed := w.commitOn(root)
			w.publish(reviewed)
			w.keep(kept(t, reviewed, nil))
			w.publish(w.commitOn(root))
		}, "review", "lost", 0, 0},
		{"a branch moved back behind the reviewed head", func(w *twoSources, root string) {
			reviewed := w.commitOn(root)
			w.publish(reviewed)
			w.keep(kept(t, reviewed, nil))
			w.publish(root)
		}, "review", "lost", 0, 0},
		{"a branch replaced by an unrelated history", func(w *twoSources, root string) {
			w.keep(kept(t, root, nil))
			w.publish(w.commitOn())
		}, "review", "lost", 0, 0},
		{"a reviewed head nobody holds", func(w *twoSources, root string) { w.keep(kept(t, nobodys, nil)) }, "review", "lost", 0, 0},
		{"a stopped phase whose branch was rewritten", func(w *twoSources, root string) {
			reviewed := w.commitOn(root)
			w.publish(reviewed)
			w.keep(kept(t, reviewed, stopped))
			w.publish(w.commitOn(root))
		}, "stopped", "", 0, 0},
		{"a stop on a pull request whose branch is another change", func(w *twoSources, root string) {
			reviewed := w.commitOn(root)
			w.publish(reviewed)
			w.keep(kept(t, reviewed, stopped))
			w.publish(w.commitOn(root))
			w.git("push", "--quiet", "--force", "origin", reviewed+":refs/pull/7/head")
			w.hub.refs["pull/7/head"] = reviewed
		}, "review", "lost", 0, 0},
		{"a stop on a pull request that is not there", func(w *twoSources, root string) {
			reviewed := w.commitOn(root)
			w.publish(reviewed)
			w.keep(kept(t, reviewed, stopped))
			w.publish(w.commitOn(root))
			w.git("push", "--quiet", "origin", ":refs/pull/7/head")
			delete(w.hub.refs, "pull/7/head")
		}, "review", "lost", 0, 0},
		{"an open pass", func(w *twoSources, root string) {
			w.keep(kept(t, root, openedAt(root)))
			w.publish(w.commitOn(root))
		}, "open", "", 0, 0},
		{"an open pass whose start was rewritten", func(w *twoSources, root string) {
			start := w.commitOn(root)
			w.publish(start)
			w.keep(kept(t, root, openedAt(start)))
			w.publish(w.commitOn(root))
		}, "rejected", "", 1, 0},
		{"a rejected report whose commits were rewritten", func(w *twoSources, root string) {
			start := w.commitOn(root)
			fix := w.commitOn(start)
			w.publish(fix)
			w.keep(kept(t, root, openedAt(start, fix)))
			w.publish(w.commitOn(root))
		}, "rejected", "", 2, 0},
		{"a rejected report of a commit nobody holds", func(w *twoSources, root string) {
			w.keep(kept(t, root, openedAt(root, nobodys)))
		}, "rejected", "", 1, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newTwoSources(t)
			c.make(w, w.head())
			fresh := w.clone(w.remote)

			states := map[string]map[string]any{"the first clone": w.prStatus(), "a clone made since": fresh.prStatus()}
			for _, unknown := range []int{404, 422} {
				w.hub.unknown = unknown
				state, head, err := githubhistory.Status(context.Background(), w.hub.client(), github.PullRequest{Number: 7, HeadRef: "feat"})
				if err != nil || head != w.hub.refs["heads/feat"] {
					t.Fatalf("GitHub's state is at %q, %v", head, err)
				}
				body, err := ledgerdoc.Dumps(state)
				if err != nil {
					t.Fatal(err)
				}
				var out map[string]any
				if err := json.Unmarshal(body, &out); err != nil {
					t.Fatal(err)
				}
				states[fmt.Sprintf("GitHub answering %d", unknown)] = out
			}
			for _, got := range states {
				// Only a clone names where it read the ledger.
				delete(got, "ledger")
			}
			for source, got := range states {
				if state := ledgerdoc.AsString(got["ledger_state"]); got["next"] != c.next || state != c.ledger {
					t.Errorf("%s: the phase is %v, ledger %q; want %s, ledger %q", source, got["next"], state, c.next, c.ledger)
				}
				if missing, unreviewed := ledgerdoc.AsList(got["missing"]), ledgerdoc.AsList(got["unreviewed"]); len(missing) != c.missing || len(unreviewed) != c.unreviewed {
					t.Errorf("%s: %d commits missing and %d unreviewed, want %d and %d", source, len(missing), len(unreviewed), c.missing, c.unreviewed)
				}
				if !reflect.DeepEqual(got, states["the first clone"]) {
					t.Errorf("%s reads\n%v\nand the first clone\n%v", source, got, states["the first clone"])
				}
			}
			sameAnswers(t, w, fresh, nobodys)
		})
	}
}

// sameAnswers asks each source about every pair of the first commits of w and a commit
// nobody holds.
func sameAnswers(t *testing.T, w *twoSources, fresh *repo, nobodys string) {
	t.Helper()
	git := gitHistory{git: reviewgit.Repo{Dir: w.dir}}
	since := gitHistory{git: reviewgit.Repo{Dir: fresh.dir}}
	hub := githubhistory.New(context.Background(), w.hub.client(), "feat")
	commits := append(slices.Clone(w.hub.order[:min(4, len(w.hub.order))]), nobodys)
	for _, a := range commits {
		want, wantErr := git.ResolveCommit(a)
		if got, err := hub.ResolveCommit(a); got != want || err != nil || wantErr != nil {
			t.Errorf("ResolveCommit(%s) is %q, %v on GitHub and %q, %v in the clone", a, got, err, want, wantErr)
		}
		for _, b := range commits {
			want, wantErr := git.IsAncestor(a, b)
			got, err := hub.IsAncestor(a, b)
			if got != want || err != nil || wantErr != nil {
				t.Errorf("IsAncestor(%s, %s) is %v, %v on GitHub and %v, %v in the clone", a, b, got, err, want, wantErr)
			}
			list, listErr := hub.CommitsBetween(a, b)
			if a == nobodys || b == nobodys || !w.hub.related(a, b) {
				if listErr == nil {
					t.Errorf("CommitsBetween(%s, %s) is %v on GitHub, which cannot compare them", a, b, list)
				}
				continue
			}
			if want, err := git.CommitsBetween(a, b); !slices.Equal(list, want) || err != nil || listErr != nil {
				t.Errorf("CommitsBetween(%s, %s) is %v, %v on GitHub and %v, %v in the clone", a, b, list, listErr, want, err)
			}
		}
		head := w.hub.refs["heads/feat"]
		held, err := since.IsAncestor(a, head)
		if got, hubErr := hub.IsAncestor(a, head); got != held || err != nil || hubErr != nil {
			t.Errorf("%s is in the branch's history: %v, %v on GitHub and %v, %v in a clone made since", a, got, hubErr, held, err)
		}
	}
}
