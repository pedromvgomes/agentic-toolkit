package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// cannedEngine answers every run with review and records the options it was
// handed, so a test reads what a run established without starting a provider.
type cannedEngine struct {
	review *reviewrun.Review
	calls  []reviewrun.Options
}

func (e *cannedEngine) run(_ context.Context, opts reviewrun.Options) (*reviewrun.Review, error) {
	e.calls = append(e.calls, opts)
	return e.review, nil
}

// costing is a finished review that spent cost.
func costing(review *reviewrun.Review, cost float64) *reviewrun.Review {
	review.CostUSD = cost
	return review
}

// postingDoer answers everything a pull request review reads, with reviews as
// the reviews query's answer, and accepts the review a run posts.
func postingDoer(baseSHA, headSHA, reviews string) *graphQLDoer {
	doer := prDoer(baseSHA, headSHA, reviews, noThreads)
	doer.rest["/repos/acme/widgets/pulls/7/reviews"] = `{"id": 1, "html_url": "https://github.test/r/1", "state": "COMMENTED"}`
	return doer
}

// reviewWith runs reviewChange against work through engine and returns what it
// established, what it wrote and its error.
func reviewWith(t *testing.T, work string, target reviewTarget, flags runFlags, seam clientSeam, engine *cannedEngine) (reviewRunResult, string, error) {
	t.Helper()
	var out bytes.Buffer
	env := &Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: io.Discard, WorkDir: work}
	res, err := reviewChange(context.Background(), env, target, flags, seam, engine.run)
	return res, out.String(), err
}

// localChange commits a change on top of work's checkout and returns the
// commit it made.
func localChange(t *testing.T, work string) string {
	t.Helper()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = work
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.WriteFile(filepath.Join(work, "b.go"), []byte("package a\n\nfunc three() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-m", "local change")
	return git("rev-parse", "HEAD")
}

// A local run names the commit its range ends at, what its panel reached and
// what it spent, and says nothing of a pull request it never touched.
func TestALocalRunReportsTheCommitItReviewedAndWhatItSpent(t *testing.T) {
	work, _, _ := prRepo(t)
	head := localChange(t, work)
	engine := &cannedEngine{review: costing(reviewFor(true), 0.25)}

	res, out, err := reviewWith(t, work, reviewTarget{base: "main", head: "HEAD", context: "worktree"}, runFlags{}, clientSeam{}, engine)
	if err != nil {
		t.Fatalf("a local run whose panel answered failed: %v", err)
	}
	if len(engine.calls) != 1 || engine.calls[0].Head != "HEAD" {
		t.Fatalf("the engine was handed %+v, want one run ending at HEAD", engine.calls)
	}
	want := reviewRunResult{HeadSHA: head, Available: true, CostUSD: 0.25, Fingerprints: []string{}}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("the local run established %+v, want %+v", res, want)
	}
	if !strings.Contains(out, "panel:") {
		t.Errorf("the local run did not render its review:\n%s", out)
	}
}

// A working-tree review ends at no commit, so it names none.
func TestALocalRunOfTheWorkingTreeNamesNoCommit(t *testing.T) {
	work, _, _ := prRepo(t)
	engine := &cannedEngine{review: reviewFor(true)}

	res, _, err := reviewWith(t, work, reviewTarget{base: "main", context: "worktree"}, runFlags{}, clientSeam{}, engine)
	if err != nil {
		t.Fatalf("a working-tree review failed: %v", err)
	}
	if res.HeadSHA != "" || !res.Available {
		t.Errorf("a working-tree review established %+v, want no commit and a verdict", res)
	}
}

// A pull request run that posts names the head it reviewed, the branch that
// head is on and the scope it printed, beside what its panel reached and spent.
func TestAPullRequestRunThatPostsReportsTheHeadItReviewed(t *testing.T) {
	work, baseSHA, headSHA := prRepo(t)
	engine := &cannedEngine{review: costing(reviewFor(true), 1.5)}
	seam := clientSeam{dir: registration(t), doer: postingDoer(baseSHA, headSHA, reviewsOf())}

	res, out, err := reviewWith(t, work, reviewTarget{pr: 7}, runFlags{}, seam, engine)
	if err != nil {
		t.Fatalf("a posting run failed: %v", err)
	}
	if !strings.Contains(out, "Posted one review to acme/widgets#7") {
		t.Fatalf("the run did not post:\n%s", out)
	}
	if res.Scope == "" || !strings.Contains(out, "scope:    "+res.Scope+"\n") {
		t.Errorf("the scope %q is not the one the run printed:\n%s", res.Scope, out)
	}
	res.Scope = ""
	want := reviewRunResult{HeadSHA: headSHA, HeadRef: "feature/x", DocsBase: baseSHA, Available: true, CostUSD: 1.5, Fingerprints: []string{}}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("the posting run established %+v, want %+v", res, want)
	}
}

// The base commit GitHub gives for a pull request stays where the base branch was
// at the last push, so the rules the review reads come from the branch itself: a
// risk its owner has since stopped accepting must not still excuse a finding.
func TestAPullRequestIsReviewedAgainstTheBaseBranchsNewestDocuments(t *testing.T) {
	work, baseSHA, headSHA := prRepo(t)
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	// The checkout does not hold the tip, as one that last fetched before the base
	// moved on does not.
	origin := git(work, "config", "remote.origin.pushurl")
	tip := git(origin, "commit-tree", "-p", baseSHA, "-m", "the base moves on", baseSHA+"^{tree}")
	git(origin, "update-ref", "refs/heads/main", tip)
	engine := &cannedEngine{review: costing(reviewFor(true), 1.5)}
	seam := clientSeam{dir: registration(t), doer: postingDoer(baseSHA, headSHA, reviewsOf())}

	res, _, err := reviewWith(t, work, reviewTarget{pr: 7}, runFlags{}, seam, engine)
	if err != nil {
		t.Fatal(err)
	}
	if len(engine.calls) != 1 || engine.calls[0].DocsBase != tip || res.DocsBase != tip {
		t.Errorf("documents read at %+v and recorded at %q, want the branch's tip %s", engine.calls, res.DocsBase, tip)
	}
	if engine.calls[0].OriginBase != baseSHA {
		t.Errorf("the change is measured from %s, want %s", engine.calls[0].OriginBase, baseSHA)
	}
}

// Without the base branch there are no rules to read, and a review that ran all the
// same would pass over what the repository states.
func TestAReviewIsRefusedWhenItsBaseBranchIsGone(t *testing.T) {
	work, _, _ := prRepo(t)
	if tip, err := baseTip(context.Background(), work, "gone"); tip != "" || err == nil || !strings.Contains(err.Error(), "has no branch gone") {
		t.Errorf("tip %q, err %v", tip, err)
	}
	if tip, err := baseTip(context.Background(), t.TempDir(), "main"); tip != "" || err == nil {
		t.Errorf("a remote that cannot be read answered %q, err %v", tip, err)
	}
}

// A head that already carries a completed review runs no panel: the run names
// the head and says it was already reviewed, and claims no verdict or spend
// of its own.
func TestAPullRequestRunOnAnAlreadyReviewedHeadSaysSoAndSpendsNothing(t *testing.T) {
	work, baseSHA, headSHA := prRepo(t)
	engine := &cannedEngine{review: costing(reviewFor(true), 1.5)}
	seam := clientSeam{dir: registration(t), doer: postingDoer(baseSHA, headSHA, reviewedBy(headSHA, true))}

	res, out, err := reviewWith(t, work, reviewTarget{pr: 7}, runFlags{}, seam, engine)
	if err != nil {
		t.Fatalf("the no-op failed: %v", err)
	}
	if len(engine.calls) != 0 {
		t.Errorf("the no-op ran a panel: %+v", engine.calls)
	}
	if !strings.Contains(out, "already carries a completed review") {
		t.Errorf("the no-op did not say so:\n%s", out)
	}
	want := reviewRunResult{HeadSHA: headSHA, HeadRef: "feature/x", AlreadyReviewed: true}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("the no-op established %+v, want %+v", res, want)
	}
}

// A run whose panel reached no verdict fails, and still carries the head and
// what the panel spent getting nowhere.
func TestARunThatReachesNoVerdictReportsItBesideItsError(t *testing.T) {
	work, baseSHA, headSHA := prRepo(t)

	t.Run("pull request", func(t *testing.T) {
		engine := &cannedEngine{review: costing(reviewFor(false), 0.75)}
		seam := clientSeam{dir: registration(t), doer: postingDoer(baseSHA, headSHA, reviewsOf())}
		res, _, err := reviewWith(t, work, reviewTarget{pr: 7}, runFlags{}, seam, engine)
		if err == nil || !strings.Contains(err.Error(), "could not reach a verdict") {
			t.Fatalf("a review with no verdict did not fail the run: %v", err)
		}
		if res.Available || res.AlreadyReviewed || res.Relayed || res.HeadSHA != headSHA || res.CostUSD != 0.75 {
			t.Errorf("a review with no verdict established %+v", res)
		}
	})

	t.Run("blocked", func(t *testing.T) {
		blocked := costing(reviewFor(false), 0)
		blocked.Blocked = true
		engine := &cannedEngine{review: blocked}
		seam := clientSeam{dir: registration(t), doer: postingDoer(baseSHA, headSHA, reviewsOf())}
		res, out, err := reviewWith(t, work, reviewTarget{pr: 7}, runFlags{}, seam, engine)
		if err == nil {
			t.Fatal("a blocked review did not fail the run")
		}
		if !strings.Contains(out, "Nothing was posted.") {
			t.Errorf("a blocked review was posted:\n%s", out)
		}
		if res.Available || res.Relayed || res.HeadSHA != headSHA {
			t.Errorf("a blocked review established %+v", res)
		}
	})

	t.Run("local", func(t *testing.T) {
		engine := &cannedEngine{review: costing(reviewFor(false), 0.5)}
		res, _, err := reviewWith(t, work, reviewTarget{base: "main", context: "worktree"}, runFlags{}, clientSeam{}, engine)
		if err == nil {
			t.Fatal("a local review with no verdict did not fail the run")
		}
		if res.Available || res.CostUSD != 0.5 {
			t.Errorf("a local review with no verdict established %+v", res)
		}
	})
}

// A review handed to a relay says it was, and still carries what the panel
// that ran here reached and spent.
func TestARelayedRunSaysItWasRelayed(t *testing.T) {
	work, baseSHA, headSHA := prRepo(t)
	engine := &cannedEngine{review: costing(reviewFor(true), 2)}
	net := &relayNet{conclusion: "success", next: prDoer(baseSHA, headSHA, reviewsOf(), noThreads)}
	seam := clientSeam{dir: unregistered(t), doer: net, getenv: environment(relayed())}

	res, _, err := reviewWith(t, work, reviewTarget{pr: 7}, runFlags{}, seam, engine)
	if err != nil {
		t.Fatalf("a relayed run failed: %v", err)
	}
	if len(net.relayCalls()) == 0 {
		t.Fatal("the review never reached the relay")
	}
	if !res.Relayed || !res.Available || res.CostUSD != 2 || res.HeadSHA != headSHA {
		t.Errorf("a relayed run established %+v", res)
	}
}

// A review withheld with --no-post goes nowhere, relay or not.
func TestAWithheldRunIsNotRelayed(t *testing.T) {
	work, baseSHA, headSHA := prRepo(t)
	engine := &cannedEngine{review: reviewFor(true)}
	net := &relayNet{conclusion: "success", next: prDoer(baseSHA, headSHA, reviewsOf(), noThreads)}
	seam := clientSeam{dir: unregistered(t), doer: net, getenv: environment(relayed())}

	res, _, err := reviewWith(t, work, reviewTarget{pr: 7}, runFlags{noPost: true}, seam, engine)
	if err != nil {
		t.Fatalf("a withheld run failed: %v", err)
	}
	if res.Relayed || len(net.relayCalls()) > 0 {
		t.Errorf("a withheld run was relayed: %+v, %v", res, net.relayCalls())
	}
}

// A ref that begins with a dash is refused before git runs, so it is never
// read as an option.
func TestCommitOfRefusesARefThatBeginsWithADash(t *testing.T) {
	work := initRepo(t)
	if sha, err := commitOf(work, "--abbrev-ref"); err == nil || sha != "" {
		t.Errorf("a ref beginning with a dash resolved to %q: %v", sha, err)
	}
}

// A ref naming nothing resolves to no commit and an error.
func TestCommitOfReturnsNoCommitForARefThatNamesNothing(t *testing.T) {
	work := initRepo(t)
	if sha, err := commitOf(work, "no-such-ref"); err == nil || sha != "" {
		t.Errorf("a ref naming nothing resolved to %q: %v", sha, err)
	}
}

// A ref naming a commit resolves to that commit's full SHA.
func TestCommitOfResolvesARefToItsCommit(t *testing.T) {
	work := initRepo(t)
	want := localChange(t, work)
	sha, err := commitOf(work, "HEAD")
	if err != nil || sha != want {
		t.Errorf("HEAD resolved to %q: %v, want %q", sha, err, want)
	}
}
