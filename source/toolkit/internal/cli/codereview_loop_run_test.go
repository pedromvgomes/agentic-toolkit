package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/loopstate"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// loopGit runs git in work and returns what it printed, trimmed.
func loopGit(t *testing.T, work string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = work
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// loopRepo is prRepo's checkout on branch, the head branch of pull request 7
// when it is feature/x, with nothing committed on it yet.
func loopRepo(t *testing.T, branch string) (work, baseSHA, headSHA string) {
	t.Helper()
	work, baseSHA, headSHA = prRepo(t)
	loopGit(t, work, "checkout", "--quiet", "-b", branch)
	return work, baseSHA, headSHA
}

// prLoopRepo is prRepo's checkout on branch at pull request 7's head, as a
// branch whose every commit is pushed is.
func prLoopRepo(t *testing.T, branch string) (work, baseSHA, headSHA string) {
	t.Helper()
	work, baseSHA, headSHA = prRepo(t)
	loopGit(t, work, "fetch", "--quiet", "origin", "refs/pull/7/head")
	loopGit(t, work, "checkout", "--quiet", "-b", branch, headSHA)
	return work, baseSHA, headSHA
}

// ledgerOf is the path of work's ledger for phase.
func ledgerOf(t *testing.T, work, phase string) string {
	t.Helper()
	var out bytes.Buffer
	if code, err := reviewloop.Path(reviewloop.Options{Dir: work, Stdout: &out}, phase); code != 0 || err != nil {
		t.Fatalf("the ledger path: %d %v", code, err)
	}
	return strings.TrimSpace(out.String())
}

// storedLedger is work's ledger for phase as it is stored.
func storedLedger(t *testing.T, work, phase string) map[string]any {
	t.Helper()
	var data []byte
	if phase == "pr" {
		loopGit(t, work, "fetch", "--quiet", "origin", loopstate.Branch)
		_, path, _ := strings.Cut(loopstate.Name(loopGit(t, work, "symbolic-ref", "--short", "HEAD")), ":")
		data = []byte(loopGit(t, work, "show", "FETCH_HEAD:"+path))
	} else {
		var err error
		if data, err = os.ReadFile(ledgerOf(t, work, phase)); err != nil {
			t.Fatal(err)
		}
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// sharedState is the head of the branch the pr phase's ledgers are kept on, and
// empty when work's remote has none.
func sharedState(t *testing.T, work string) string {
	t.Helper()
	return loopGit(t, work, "ls-remote", "origin", loopstate.Branch)
}

// openReview is the review the open step of work's ledger for phase holds,
// and nil when it holds none.
func openReview(t *testing.T, work, phase string) map[string]any {
	t.Helper()
	open, _ := storedLedger(t, work, phase)["open"].(map[string]any)
	reviewed, _ := open["reviewed"].(map[string]any)
	return reviewed
}

// recordLocalPass records the local phase's open pass as a step that landed
// commits, with originBase as the phase's origin base.
func recordLocalPass(t *testing.T, work string, commits []string, originBase string) {
	t.Helper()
	ledger, lost, err := reviewloop.Load(work, "local")
	if err != nil || ledger == nil {
		t.Fatalf("the ledger did not load: %v %q", err, lost)
	}
	defer ledger.Release()
	ledger.AppendPass(reviewloop.Step{HeadAfter: loopGit(t, work, "rev-parse", "HEAD"), Commits: commits}, nil, originBase)
	ledger.ClearOpen()
	if err := ledger.Save(); err != nil {
		t.Fatal(err)
	}
}

// loopRunIn runs `loop run` in work through engine and returns what it wrote
// on stdout and stderr, and its error.
func loopRunIn(t *testing.T, work string, a loopRunArgs, seam clientSeam, engine reviewEngine) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := &Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, WorkDir: work}
	err := loopRun(context.Background(), env, a, seam, engine)
	return out.String(), errOut.String(), err
}

// wantRefused fails unless err is a refusal that exits 1 and stderr says why.
func wantRefused(t *testing.T, what string, err error, stderr, why string) {
	t.Helper()
	var coded *spec.CodedError
	if !errors.As(err, &coded) || coded.Code() != 1 || !strings.Contains(stderr, "refused: "+why) {
		t.Errorf("%s was not refused with %q: %v\n%s", what, why, err, stderr)
	}
}

// The first local pass of a phase with no ledger reviews the whole branch,
// and records the head it read and what it cost in the pass it opened.
func TestLoopRunOpensTheFirstLocalPassAndRecordsItsReview(t *testing.T) {
	t.Parallel()
	work, _, _ := loopRepo(t, "feature/x")
	head := localChange(t, work)
	engine := &cannedEngine{review: costing(reviewFor(true), 0.25)}

	stdout, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine.run)
	if err != nil {
		t.Fatalf("the first pass's review failed: %v\n%s", err, stderr)
	}
	if len(engine.calls) != 1 || engine.calls[0].Head != head {
		t.Fatalf("the engine was handed %+v, want one review of the whole branch", engine.calls)
	}
	if !strings.Contains(stdout, "panel:") {
		t.Errorf("the review was not printed:\n%s", stdout)
	}
	if !strings.HasSuffix(stderr, "agtk: loop run: pass 1 of 5, review recorded\n") {
		t.Errorf("stderr does not name the pass:\n%s", stderr)
	}
	reviewed := openReview(t, work, "local")
	if reviewed["head"] != head || reviewed["available"] != true || reviewed["already_reviewed"] != false || reviewed["cost_usd"] != 0.25 {
		t.Errorf("the pass holds the review %v, want head %s, a verdict and its cost", reviewed, head)
	}
	if max := storedLedger(t, work, "local")["max"]; max != float64(reviewloop.DefaultMax) {
		t.Errorf("the ledger was created with a cap of %v, want %d", max, reviewloop.DefaultMax)
	}
}

// An untracked file is no part of the first pass: it reviews commits up to the
// head the pass records, never the working tree.
func TestLoopRunFirstLocalPassReviewsTheHeadItRecordsNotTheWorkingTree(t *testing.T) {
	t.Parallel()
	work, _, _ := loopRepo(t, "feature/x")
	head := localChange(t, work)
	writeTestFile(t, work, "untracked.go", "package a\n\nfunc stray() {}\n")
	engine := &cannedEngine{review: reviewFor(true)}

	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine.run); err != nil {
		t.Fatalf("the first pass's review failed: %v\n%s", err, stderr)
	}
	if len(engine.calls) != 1 || engine.calls[0].Head != head {
		t.Fatalf("the engine was handed %+v, want one review ending at head %s", engine.calls, head)
	}
	if reviewed := openReview(t, work, "local"); reviewed["head"] != head {
		t.Errorf("the pass holds the review %v, want head %s", reviewed, head)
	}
}

// A review that reaches no verdict records nothing and leaves its pass open:
// the rerun reviews in the same pass and spends nothing of the cap.
func TestLoopRunLeavesThePassOpenWhenTheReviewReachesNoVerdict(t *testing.T) {
	t.Parallel()
	work, _, _ := loopRepo(t, "feature/x")
	localChange(t, work)

	_, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, (&cannedEngine{review: reviewFor(false)}).run)
	if err == nil || !strings.Contains(err.Error(), "could not reach a verdict") {
		t.Fatalf("a review with no verdict did not fail with the engine's error: %v", err)
	}
	if !strings.HasSuffix(stderr, "agtk: loop run: pass 1 of 5, no verdict; the pass stays open\n") {
		t.Errorf("stderr does not say the pass stays open:\n%s", stderr)
	}
	if reviewed := openReview(t, work, "local"); reviewed != nil {
		t.Errorf("a review with no verdict was recorded: %v", reviewed)
	}

	_, stderr, err = loopRunIn(t, work, loopRunArgs{}, clientSeam{}, (&cannedEngine{review: reviewFor(true)}).run)
	if err != nil || !strings.HasSuffix(stderr, "agtk: loop run: pass 1 of 5, review recorded\n") {
		t.Fatalf("the rerun did not review in the same pass: %v\n%s", err, stderr)
	}
	ledger := storedLedger(t, work, "local")
	if steps, _ := ledger["steps"].([]any); len(steps) != 0 {
		t.Errorf("a rerun recorded steps: %v", steps)
	}
	if pass := ledger["open"].(map[string]any)["pass"]; pass != 1.0 {
		t.Errorf("the rerun reviewed in pass %v, want 1", pass)
	}
}

// A pass takes one review: a second run in it is refused until it is triaged
// and recorded, and runs no panel.
func TestLoopRunRefusesASecondReviewInTheSamePass(t *testing.T) {
	t.Parallel()
	work, _, _ := loopRepo(t, "feature/x")
	localChange(t, work)
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, (&cannedEngine{review: reviewFor(true)}).run); err != nil {
		t.Fatalf("the first review failed: %v\n%s", err, stderr)
	}
	engine := &cannedEngine{review: reviewFor(true)}
	_, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine.run)
	wantRefused(t, "a second review in the pass", err, stderr, "this pass already holds its review; triage it")
	if len(engine.calls) != 0 {
		t.Errorf("a refused review ran a panel: %+v", engine.calls)
	}
}

// A local pass after the first reviews the range the ledger gives it, from
// the pass before it to where it began, judged against the origin base the
// first pass recorded.
func TestLoopRunGivesALaterLocalPassItsRangeFromTheLedger(t *testing.T) {
	t.Parallel()
	work, baseSHA, _ := loopRepo(t, "feature/x")
	first := localChange(t, work)
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, (&cannedEngine{review: reviewFor(true)}).run); err != nil {
		t.Fatalf("the first review failed: %v\n%s", err, stderr)
	}
	writeTestFile(t, work, "c.go", "package a\n\nfunc four() {}\n")
	loopGit(t, work, "add", "-A")
	loopGit(t, work, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "--quiet", "-m", "fix")
	fix := loopGit(t, work, "rev-parse", "HEAD")
	recordLocalPass(t, work, []string{fix}, baseSHA)

	engine := &cannedEngine{review: reviewFor(true)}
	_, stderr, err := loopRunIn(t, work, loopRunArgs{panel: "quick"}, clientSeam{}, engine.run)
	if err != nil {
		t.Fatalf("the second review failed: %v\n%s", err, stderr)
	}
	if len(engine.calls) != 1 {
		t.Fatalf("the engine ran %d times, want 1", len(engine.calls))
	}
	got := engine.calls[0]
	if got.Base != first || got.Head != fix || got.OriginBase != baseSHA || got.Panel != "quick" {
		t.Errorf("the second pass reviewed base %s head %s origin %s panel %q, want %s..%s against %s with the quick panel",
			got.Base, got.Head, got.OriginBase, got.Panel, first, fix, baseSHA)
	}
	if !strings.HasSuffix(stderr, "agtk: loop run: pass 2 of 5, review recorded\n") {
		t.Errorf("stderr does not name the second pass:\n%s", stderr)
	}
	if reviewed := openReview(t, work, "local"); reviewed["head"] != fix {
		t.Errorf("the second pass holds the review %v, want head %s", reviewed, fix)
	}
}

// A ledger without an origin base must not let the narrowed range stand in for
// it: code added in earlier passes would be judged preexisting.
func TestLoopRunAnchorsALaterPassAtTheWholeBranchWhenTheLedgerHoldsNoOriginBase(t *testing.T) {
	t.Parallel()
	work, baseSHA, _ := loopRepo(t, "feature/x")
	first := localChange(t, work)
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, (&cannedEngine{review: reviewFor(true)}).run); err != nil {
		t.Fatalf("the first review failed: %v\n%s", err, stderr)
	}
	writeTestFile(t, work, "c.go", "package a\n\nfunc four() {}\n")
	loopGit(t, work, "add", "-A")
	loopGit(t, work, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "--quiet", "-m", "fix")
	fix := loopGit(t, work, "rev-parse", "HEAD")
	recordLocalPass(t, work, []string{fix}, "")

	engine := &cannedEngine{review: reviewFor(true)}
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine.run); err != nil {
		t.Fatalf("the second review failed: %v\n%s", err, stderr)
	}
	if len(engine.calls) != 1 {
		t.Fatalf("the engine ran %d times, want 1", len(engine.calls))
	}
	got := engine.calls[0]
	if got.Base != first || got.OriginBase != baseSHA {
		t.Errorf("the second pass reviewed base %s against origin %s, want base %s against the whole branch's base %s",
			got.Base, got.OriginBase, first, baseSHA)
	}
}

// The default branch merged into the branch between passes widens the pass to
// the whole branch, read from what was merged, and leaves the origin base behind
// that range.
func TestLoopRunReviewsTheWholeBranchWhenTheDefaultBranchIsMergedIn(t *testing.T) {
	t.Parallel()
	work, baseSHA, _ := loopRepo(t, "feature/x")
	localChange(t, work)
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, (&cannedEngine{review: reviewFor(true)}).run); err != nil {
		t.Fatalf("the first review failed: %v\n%s", err, stderr)
	}
	commit := func(name, body, msg string) {
		writeTestFile(t, work, name, body)
		loopGit(t, work, "add", "-A")
		loopGit(t, work, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "--quiet", "-m", msg)
	}
	loopGit(t, work, "checkout", "--quiet", "main")
	commit("upstream.go", "package a\n\nfunc upstream() {}\n", "upstream")
	loopGit(t, work, "update-ref", "refs/remotes/origin/main", "main")
	upstream := loopGit(t, work, "rev-parse", "HEAD")
	loopGit(t, work, "checkout", "--quiet", "feature/x")
	loopGit(t, work, "-c", "user.email=t@t", "-c", "user.name=t", "merge", "--quiet", "--no-ff", "-m", "merge default", "main")
	commit("c.go", "package a\n\nfunc four() {}\n", "fix")
	recordLocalPass(t, work, []string{loopGit(t, work, "rev-parse", "HEAD")}, "")

	engine := &cannedEngine{review: reviewFor(true)}
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine.run); err != nil {
		t.Fatalf("the second review failed: %v\n%s", err, stderr)
	}
	if len(engine.calls) != 1 {
		t.Fatalf("the engine ran %d times, want 1", len(engine.calls))
	}
	got := engine.calls[0]
	if got.Base != upstream || got.OriginBase != baseSHA {
		t.Errorf("the second pass reviewed base %s against origin %s, want base %s against origin %s",
			got.Base, got.OriginBase, upstream, baseSHA)
	}
	if !review.IsAncestor(work, got.OriginBase, got.Base) {
		t.Errorf("origin base %s is not an ancestor of the pass's base %s", got.OriginBase, got.Base)
	}
}

// With no default branch to compare against there is nothing to have merged, and
// a base git cannot resolve fails the pass rather than narrowing it unnoticed.
func TestMergedSinceBaseFailsOnWhatGitCannotResolve(t *testing.T) {
	t.Parallel()
	work, baseSHA, _ := loopRepo(t, "feature/x")
	head := localChange(t, work)
	unknown := strings.Repeat("0", 40)
	for _, c := range []struct{ name, dir, whole, reviewBase, head string }{
		{"not a repository", t.TempDir(), "", baseSHA, head},
		{"an unknown whole branch", work, "no-such-branch", baseSHA, head},
		{"an unknown head", work, "", baseSHA, unknown},
	} {
		if base, err := mergedSinceBase(c.dir, c.whole, c.reviewBase, c.head); err == nil || base != "" {
			t.Errorf("%s: mergedSinceBase = %q (%v), want no base and an error", c.name, base, err)
		}
	}

	env := &Env{WorkDir: work, Stdout: io.Discard, Stderr: io.Discard}
	pass := reviewloop.Pass{ReviewBase: unknown, OriginBase: baseSHA, Head: head}
	engine := &cannedEngine{review: reviewFor(true)}
	if _, err := reviewLoopPass(context.Background(), env, loopRunArgs{}, pass, "local", clientSeam{}, engine.run); err == nil || len(engine.calls) != 0 {
		t.Errorf("a pass whose review base is unknown ran %d reviews with error %v, want none and an error", len(engine.calls), err)
	}

	loopGit(t, work, "update-ref", "-d", "refs/remotes/origin/main")
	loopGit(t, work, "branch", "--quiet", "-D", "main")
	if base, err := mergedSinceBase(work, "", baseSHA, head); err != nil || base != "" {
		t.Errorf("with no default branch mergedSinceBase = %q (%v), want nothing merged", base, err)
	}
}

// writeTestFile writes body to name in dir.
func writeTestFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A phase that is not due a review is refused, naming what it does instead,
// and no panel runs.
func TestLoopRunRefusesAPhaseThatIsNotDueAReview(t *testing.T) {
	t.Parallel()
	t.Run("capped", func(t *testing.T) {
		work, _, _ := loopRepo(t, "feature/x")
		if code, err := reviewloop.Begin(reviewloop.Options{Dir: work}, reviewloop.BeginOptions{Phase: "local", Step: "pass", Max: 1}); code != 0 || err != nil {
			t.Fatalf("begin: %d %v", code, err)
		}
		fix := localChange(t, work)
		recordLocalPass(t, work, []string{fix}, "")
		engine := &cannedEngine{review: reviewFor(true)}
		_, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine.run)
		wantRefused(t, "a review past the cap", err, stderr, "the phase is capped")
		if !strings.Contains(stderr, "A person decides whether it runs past its cap: on their word, run `agtk code-review loop raise --phase local") {
			t.Errorf("the refusal does not say a person raises the cap:\n%s", stderr)
		}
		if len(engine.calls) != 0 {
			t.Errorf("a capped phase ran a panel: %+v", engine.calls)
		}
	})
	t.Run("check", func(t *testing.T) {
		work, _, _ := loopRepo(t, "feature/x")
		localChange(t, work)
		if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, (&cannedEngine{review: reviewFor(true)}).run); err != nil {
			t.Fatalf("the first review failed: %v\n%s", err, stderr)
		}
		ledger, _, err := reviewloop.Load(work, "local")
		if err != nil {
			t.Fatal(err)
		}
		ledger.AppendPass(reviewloop.Step{HeadAfter: loopGit(t, work, "rev-parse", "HEAD")},
			[]map[string]any{{"fingerprint": "fp-1", "outcome": "dismissed", "dismissal_check": nil}}, "")
		ledger.ClearOpen()
		err = ledger.Save()
		ledger.Release()
		if err != nil {
			t.Fatal(err)
		}
		engine := &cannedEngine{review: reviewFor(true)}
		_, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine.run)
		wantRefused(t, "a review with a check due", err, stderr,
			"the phase is check: a Dismissal check is due, opened with `agtk code-review loop begin --phase local --step check`")
		if len(engine.calls) != 0 {
			t.Errorf("a phase due its check ran a panel: %+v", engine.calls)
		}
	})
	t.Run("clean", func(t *testing.T) {
		work, _, _ := loopRepo(t, "feature/x")
		localChange(t, work)
		if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, (&cannedEngine{review: reviewFor(true)}).run); err != nil {
			t.Fatalf("the first review failed: %v\n%s", err, stderr)
		}
		recordLocalPass(t, work, nil, "")
		engine := &cannedEngine{review: reviewFor(true)}
		_, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine.run)
		wantRefused(t, "a review of a clean phase", err, stderr, "the phase is clean")
		if len(engine.calls) != 0 {
			t.Errorf("a clean phase ran a panel: %+v", engine.calls)
		}
	})
}

// The review is recorded into the ledger as it stands when the review ends,
// so a raise of the cap made while the review ran is kept.
func TestLoopRunKeepsARaiseMadeWhileTheReviewRan(t *testing.T) {
	t.Parallel()
	work, _, _ := loopRepo(t, "feature/x")
	localChange(t, work)
	engine := func(context.Context, reviewrun.Options) (*reviewrun.Review, error) {
		if code, err := reviewloop.Raise(reviewloop.Options{Dir: work}, reviewloop.RaiseOptions{Phase: "local", Max: 8}); code != 0 || err != nil {
			t.Errorf("the raise during the review: %d %v", code, err)
		}
		return reviewFor(true), nil
	}
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine); err != nil {
		t.Fatalf("the review failed: %v\n%s", err, stderr)
	}
	ledger := storedLedger(t, work, "local")
	if ledger["max"] != 8.0 {
		t.Errorf("recording the review lost the raise: max is %v", ledger["max"])
	}
	if raised, _ := ledger["raised"].([]any); len(raised) != 1 {
		t.Errorf("recording the review lost the raise's record: %v", ledger["raised"])
	}
	if openReview(t, work, "local") == nil {
		t.Error("the review was not recorded beside the raise")
	}
}

// A pull request review posts, and its pass records the head GitHub reported,
// the scope it read and what it cost. With --json, stdout is the review's JSON
// and nothing else.
func TestLoopRunReviewsAPullRequestAndRecordsTheHeadItReviewed(t *testing.T) {
	t.Parallel()
	work, baseSHA, headSHA := prLoopRepo(t, "feature/x")
	engine := &cannedEngine{review: costing(reviewFor(true), 1.5)}
	seam := clientSeam{dir: registration(t), doer: postingDoer(baseSHA, headSHA, reviewsOf())}

	stdout, stderr, err := loopRunIn(t, work, loopRunArgs{pr: 7, json: true}, seam, engine.run)
	if err != nil {
		t.Fatalf("the pull request review failed: %v\n%s", err, stderr)
	}
	if !json.Valid([]byte(stdout)) {
		t.Errorf("stdout under --json is not one JSON document:\n%s", stdout)
	}
	if !strings.HasSuffix(stderr, "agtk: loop run: pass 1 of 5, review recorded\n") {
		t.Errorf("stderr does not name the pass:\n%s", stderr)
	}
	reviewed := openReview(t, work, "pr")
	if reviewed["head"] != headSHA || reviewed["available"] != true || reviewed["cost_usd"] != 1.5 || reviewed["scope"] == "" {
		t.Errorf("the pass holds the review %v, want head %s, a verdict, its scope and its cost", reviewed, headSHA)
	}
}

// A pull request head that already carries a completed review runs no panel,
// and its pass records that review as the one the pass holds.
func TestLoopRunRecordsAPullRequestHeadThatAlreadyCarriesAReview(t *testing.T) {
	t.Parallel()
	work, baseSHA, headSHA := prLoopRepo(t, "feature/x")
	engine := &cannedEngine{review: reviewFor(true)}
	seam := clientSeam{dir: registration(t), doer: postingDoer(baseSHA, headSHA, reviewedBy(headSHA, true))}

	_, stderr, err := loopRunIn(t, work, loopRunArgs{pr: 7}, seam, engine.run)
	if err != nil {
		t.Fatalf("the review of an already-reviewed head failed: %v\n%s", err, stderr)
	}
	if len(engine.calls) != 0 {
		t.Errorf("an already-reviewed head ran a panel: %+v", engine.calls)
	}
	if !strings.HasSuffix(stderr, "agtk: loop run: pass 1 of 5, review recorded: the head already carried one\n") {
		t.Errorf("stderr does not say the head already carried a review:\n%s", stderr)
	}
	reviewed := openReview(t, work, "pr")
	if reviewed["head"] != headSHA || reviewed["already_reviewed"] != true || reviewed["available"] != false {
		t.Errorf("the pass holds the review %v, want head %s already reviewed", reviewed, headSHA)
	}
}

// The ledger is kept per branch, so a pull request whose head branch is not
// the one checked out is refused before a panel runs or a ledger is written.
func TestLoopRunRefusesAPullRequestOnAnotherBranch(t *testing.T) {
	t.Parallel()
	work, baseSHA, headSHA := loopRepo(t, "other")
	loopGit(t, work, "push", "--quiet", "origin", "HEAD:refs/heads/other")
	engine := &cannedEngine{review: reviewFor(true)}
	seam := clientSeam{dir: registration(t), doer: postingDoer(baseSHA, headSHA, reviewsOf())}

	_, stderr, err := loopRunIn(t, work, loopRunArgs{pr: 7}, seam, engine.run)
	wantRefused(t, "a pull request on another branch", err, stderr, "pull request #7 is on feature/x, not other")
	if len(engine.calls) != 0 {
		t.Errorf("a pull request on another branch ran a panel: %+v", engine.calls)
	}
	if kept := sharedState(t, work); kept != "" {
		t.Errorf("a refused pull request wrote a ledger: %s", kept)
	}
}

// A closed pull request is no change still under review, so the run is refused
// before a panel runs or a ledger is written, even when its head was reviewed.
func TestLoopRunRefusesAClosedPullRequest(t *testing.T) {
	t.Parallel()
	work, baseSHA, headSHA := prLoopRepo(t, "feature/x")
	engine := &cannedEngine{review: reviewFor(true)}
	doer := postingDoer(baseSHA, headSHA, reviewedBy(headSHA, true))
	doer.rest["/repos/acme/widgets/pulls/7"] = fmt.Sprintf(
		`{"number": 7, "state": "closed", "base": {"sha": %q, "ref": "main"}, "head": {"sha": %q, "ref": "feature/x"}}`,
		baseSHA, headSHA)
	seam := clientSeam{dir: registration(t), doer: doer}

	_, stderr, err := loopRunIn(t, work, loopRunArgs{pr: 7}, seam, engine.run)
	wantRefused(t, "a closed pull request", err, stderr, "pull request #7 is closed: --pr names an open pull request")
	if len(engine.calls) != 0 {
		t.Errorf("a closed pull request ran a panel: %+v", engine.calls)
	}
	if kept := sharedState(t, work); kept != "" {
		t.Errorf("a refused pull request wrote a ledger: %s", kept)
	}
}

// A local commit not yet pushed is not on the pull request, so a review of the
// pull request would read the older head and the pass could reach clean with
// that commit unreviewed: the run is refused before a panel runs or a ledger
// is written.
func TestLoopRunRefusesAPullRequestWhoseHeadIsBehindTheBranch(t *testing.T) {
	t.Parallel()
	work, baseSHA, headSHA := prLoopRepo(t, "feature/x")
	unpushed := localChange(t, work)
	engine := &cannedEngine{review: reviewFor(true)}
	seam := clientSeam{dir: registration(t), doer: postingDoer(baseSHA, headSHA, reviewedBy(headSHA, true))}

	_, stderr, err := loopRunIn(t, work, loopRunArgs{pr: 7}, seam, engine.run)
	wantRefused(t, "a pull request behind the branch", err, stderr,
		"push first: feature/x is at "+headSHA[:12]+" on GitHub, and HEAD is "+unpushed[:12])
	if len(engine.calls) != 0 {
		t.Errorf("a pull request behind the branch ran a panel: %+v", engine.calls)
	}
	if kept := sharedState(t, work); kept != "" {
		t.Errorf("a refused pull request wrote a ledger: %s", kept)
	}
}

// The check made before a pass opens reads only what GitHub says of the pull
// request: the review that follows fetches and anchors it, so fetching the pull
// ref and reading the whole diff here would pay for both twice.
func TestPullRequestOnBranchFetchesNothingIntoTheRepository(t *testing.T) {
	t.Parallel()
	work, baseSHA, headSHA := loopRepo(t, "feature/x")
	seam := clientSeam{dir: registration(t), doer: postingDoer(baseSHA, headSHA, reviewsOf())}
	env := &Env{Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, WorkDir: work}

	if err := pullRequestOnBranch(context.Background(), env, 7, "feature/x", seam); err != nil {
		t.Fatalf("an open pull request on the branch was refused: %v", err)
	}
	cmd := exec.Command("git", "cat-file", "-e", headSHA+"^{commit}")
	cmd.Dir = work
	if err := cmd.Run(); err == nil {
		t.Errorf("the check fetched the pull request's head %s into the repository", headSHA)
	}
}

// headMovesAfterFirstRead answers pull request 7 with its head at first and
// with moved on every later read, as GitHub does once a push lands between
// them. posts records every request that would write to the pull request.
type headMovesAfterFirstRead struct {
	*graphQLDoer
	baseSHA, moved string
	state          string
	reads          int
	posts          []string
}

func (d *headMovesAfterFirstRead) Do(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet && strings.HasPrefix(req.URL.Path, "/repos/acme/widgets/") {
		d.posts = append(d.posts, req.Method+" "+req.URL.Path)
	}
	if req.URL.Path == "/repos/acme/widgets/pulls/7" {
		d.reads++
		if d.reads == 2 {
			state := d.state
			if state == "" {
				state = "open"
			}
			d.rest[req.URL.Path] = fmt.Sprintf(
				`{"number": 7, "state": %q, "base": {"sha": %q, "ref": "main"}, "head": {"sha": %q, "ref": "feature/x"}}`,
				state, d.baseSHA, d.moved)
		}
	}
	return d.graphQLDoer.Do(req)
}

// A push that lands before the review resolves its pull request moves the head
// past the commit the pass began at: no panel runs, nothing is posted, and the
// pass stays open holding no review.
func TestLoopRunReviewsNothingWhenThePullRequestHeadMovedBeforeTheReviewResolvedIt(t *testing.T) {
	t.Parallel()
	work, baseSHA, headSHA := prLoopRepo(t, "feature/x")
	moved := loopGit(t, work, "commit-tree", headSHA+"^{tree}", "-p", headSHA, "-m", "pushed elsewhere")
	loopGit(t, work, "push", "--quiet", "origin", moved+":refs/pull/7/head")
	engine := &cannedEngine{review: reviewFor(true)}
	doer := &headMovesAfterFirstRead{graphQLDoer: postingDoer(baseSHA, headSHA, reviewsOf()), baseSHA: baseSHA, moved: moved}
	seam := clientSeam{dir: registration(t), doer: doer}

	_, stderr, err := loopRunIn(t, work, loopRunArgs{pr: 7}, seam, engine.run)
	wantRefused(t, "a pull request whose head moved during the review", err, stderr,
		"pull request #7's head moved to "+moved[:12]+" before the review resolved it, and the pass began at "+headSHA[:12])
	if doer.reads < 2 {
		t.Fatalf("the pull request was read %d times, want once before the pass and once by the review", doer.reads)
	}
	if len(engine.calls) != 0 {
		t.Errorf("a pull request whose head moved ran a panel: %+v", engine.calls)
	}
	if len(doer.posts) != 0 {
		t.Errorf("a pull request whose head moved was written to: %v", doer.posts)
	}
	if reviewed := openReview(t, work, "pr"); reviewed != nil {
		t.Errorf("a review of a moved head was recorded: %v", reviewed)
	}
	open, _ := storedLedger(t, work, "pr")["open"].(map[string]any)
	if open["step"] != "pass" || open["head"] != headSHA {
		t.Errorf("the pass did not stay open at %s: %v", headSHA, open)
	}
}

// A pull request closed before the review resolves it, its head unchanged, is
// refused: no panel runs, nothing is posted, and the pass stays open.
func TestLoopRunReviewsNothingWhenThePullRequestWasClosedBeforeTheReviewResolvedIt(t *testing.T) {
	t.Parallel()
	work, baseSHA, headSHA := prLoopRepo(t, "feature/x")
	engine := &cannedEngine{review: reviewFor(true)}
	doer := &headMovesAfterFirstRead{graphQLDoer: postingDoer(baseSHA, headSHA, reviewsOf()), baseSHA: baseSHA, moved: headSHA, state: "closed"}
	seam := clientSeam{dir: registration(t), doer: doer}

	_, stderr, err := loopRunIn(t, work, loopRunArgs{pr: 7}, seam, engine.run)
	wantRefused(t, "a pull request closed during the review", err, stderr, "pull request #7 is closed")
	if doer.reads < 2 {
		t.Fatalf("the pull request was read %d times, want once before the pass and once by the review", doer.reads)
	}
	if len(engine.calls) != 0 {
		t.Errorf("a closed pull request ran a panel: %+v", engine.calls)
	}
	if len(doer.posts) != 0 {
		t.Errorf("a closed pull request was written to: %v", doer.posts)
	}
	if reviewed := openReview(t, work, "pr"); reviewed != nil {
		t.Errorf("a review of a closed pull request was recorded: %v", reviewed)
	}
	open, _ := storedLedger(t, work, "pr")["open"].(map[string]any)
	if open["step"] != "pass" || open["head"] != headSHA {
		t.Errorf("the pass did not stay open at %s: %v", headSHA, open)
	}
}

// A push that lands while the panel runs is not seen: the review is bound to the
// head it resolved, so that commit is the one recorded as reviewed.
func TestLoopRunRecordsTheHeadTheReviewResolvedWhenAPushLandsWhileThePanelRuns(t *testing.T) {
	t.Parallel()
	work, baseSHA, headSHA := prLoopRepo(t, "feature/x")
	moved := loopGit(t, work, "commit-tree", headSHA+"^{tree}", "-p", headSHA, "-m", "pushed elsewhere")
	doer := postingDoer(baseSHA, headSHA, reviewsOf())
	posts := &capturingDoer{next: doer}
	engine := func(context.Context, reviewrun.Options) (*reviewrun.Review, error) {
		doer.rest["/repos/acme/widgets/pulls/7"] = fmt.Sprintf(
			`{"number": 7, "state": "open", "base": {"sha": %q, "ref": "main"}, "head": {"sha": %q, "ref": "feature/x"}}`,
			baseSHA, moved)
		return reviewFor(true), nil
	}
	seam := clientSeam{dir: registration(t), doer: posts}

	_, stderr, err := loopRunIn(t, work, loopRunArgs{pr: 7}, seam, engine)
	if err != nil {
		t.Fatalf("the review failed: %v\n%s", err, stderr)
	}
	reviewed := openReview(t, work, "pr")
	if reviewed["head"] != headSHA {
		t.Errorf("the pass holds the review %v, want the head %s the review resolved", reviewed, headSHA)
	}
	if len(posts.bodies) != 1 {
		t.Fatalf("%d reviews were posted, want 1: %q", len(posts.bodies), posts.bodies)
	}
	var posted struct {
		CommitID string `json:"commit_id"`
	}
	if err := json.Unmarshal([]byte(posts.bodies[0]), &posted); err != nil {
		t.Fatalf("the posted review is not JSON: %v\n%s", err, posts.bodies[0])
	}
	if posted.CommitID != reviewed["head"] {
		t.Errorf("the review was posted against %s, want the recorded head %v", posted.CommitID, reviewed["head"])
	}
}

// capturingDoer records the body of each review posted to pull request 7 and
// delegates every request to next.
type capturingDoer struct {
	next   github.Doer
	bodies []string
}

func (d *capturingDoer) Do(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodPost && req.URL.Path == "/repos/acme/widgets/pulls/7/reviews" {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		d.bodies = append(d.bodies, string(raw))
		req.Body = io.NopCloser(bytes.NewReader(raw))
	}
	return d.next.Do(req)
}

// A relay that refuses the post, as it does when the pull request's head moved
// after the review resolved it, leaves the pass open with no review recorded.
func TestLoopRunLeavesThePassOpenWhenTheRelayRefusesThePost(t *testing.T) {
	t.Parallel()
	work, baseSHA, headSHA := prLoopRepo(t, "feature/x")
	net := &relayNet{conclusion: "failure", next: prDoer(baseSHA, headSHA, reviewsOf(), noThreads)}
	engine := &cannedEngine{review: reviewFor(true)}
	seam := clientSeam{dir: unregistered(t), doer: net, getenv: environment(relayed())}

	_, stderr, err := loopRunIn(t, work, loopRunArgs{pr: 7}, seam, engine.run)
	if err == nil {
		t.Fatalf("a refused relay post succeeded:\n%s", stderr)
	}
	if !strings.Contains(stderr, "no verdict; the pass stays open") {
		t.Errorf("the pass was not reported open: %s", stderr)
	}
	if reviewed := openReview(t, work, "pr"); reviewed != nil {
		t.Errorf("a review the relay refused was recorded: %v", reviewed)
	}
	open, _ := storedLedger(t, work, "pr")["open"].(map[string]any)
	if open["step"] != "pass" {
		t.Errorf("the pass did not stay open: %v", open)
	}
}

// Plain `code-review run` keeps no loop: it reviews a phase whose loop is
// capped, and neither writes that ledger nor creates one.
func TestPlainRunNeitherReadsNorWritesALedger(t *testing.T) {
	t.Parallel()
	work, _, _ := loopRepo(t, "feature/x")
	if code, err := reviewloop.Begin(reviewloop.Options{Dir: work}, reviewloop.BeginOptions{Phase: "local", Step: "pass", Max: 1}); code != 0 || err != nil {
		t.Fatalf("begin: %d %v", code, err)
	}
	fix := localChange(t, work)
	recordLocalPass(t, work, []string{fix}, "")
	before, err := os.ReadFile(ledgerOf(t, work, "local"))
	if err != nil {
		t.Fatal(err)
	}

	engine := &cannedEngine{review: reviewFor(true)}
	if _, _, err := reviewWith(t, work, reviewTarget{context: "worktree"}, runFlags{}, clientSeam{}, engine); err != nil {
		t.Fatalf("a plain run beside a capped loop failed: %v", err)
	}
	if len(engine.calls) != 1 {
		t.Errorf("a plain run beside a capped loop ran %d panels, want 1", len(engine.calls))
	}
	after, err := os.ReadFile(ledgerOf(t, work, "local"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("a plain run changed the ledger:\n%s\nwant:\n%s", after, before)
	}
	if kept := sharedState(t, work); kept != "" {
		t.Errorf("a plain run created a ledger: %s", kept)
	}
}

// The review's fingerprints reach the pass: every finding a pass must decide,
// and no GREEN one.
func TestLoopRunRecordsTheFingerprintsOfTheFindingsItsReviewReported(t *testing.T) {
	t.Parallel()
	work, _, _ := loopRepo(t, "feature/x")
	localChange(t, work)
	red := reviewrun.Finding{Path: "a.go", Category: "correctness", Evidence: "x := 1", Severity: review.SeverityRed}
	green := reviewrun.Finding{Path: "b.go", Category: "style", Evidence: "y := 2", Severity: review.SeverityGreen}
	engine := &cannedEngine{review: reviewFor(true, green, red)}

	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine.run); err != nil {
		t.Fatalf("the review failed: %v\n%s", err, stderr)
	}
	got, _ := openReview(t, work, "local")["fingerprints"].([]any)
	if len(got) != 1 || got[0] != red.Fingerprint() {
		t.Errorf("the pass holds fingerprints %v, want only the RED finding's %s", got, red.Fingerprint())
	}
}

// A pull request pass decides the findings that received a thread, so a
// finding on a path the pull request does not touch, stated in the review
// body alone, is not among the fingerprints the pass holds.
func TestLoopRunRecordsOnlyTheFingerprintsOfFindingsThatReceivedAThread(t *testing.T) {
	t.Parallel()
	work, baseSHA, headSHA := prLoopRepo(t, "feature/x")
	bodyOnly := reviewrun.Finding{Path: "untouched.go", Category: "correctness", Evidence: "x := 1", Severity: review.SeverityAmber}
	threaded := reviewrun.Finding{Path: "a.go", Category: "correctness", Evidence: "func inserted() {}", Severity: review.SeverityAmber}
	engine := &cannedEngine{review: reviewFor(true, bodyOnly, threaded)}
	seam := clientSeam{dir: registration(t), doer: postingDoer(baseSHA, headSHA, reviewsOf())}

	if _, stderr, err := loopRunIn(t, work, loopRunArgs{pr: 7}, seam, engine.run); err != nil {
		t.Fatalf("the pull request review failed: %v\n%s", err, stderr)
	}
	got, _ := openReview(t, work, "pr")["fingerprints"].([]any)
	if len(got) != 1 || got[0] != threaded.Fingerprint() {
		t.Errorf("the pass holds fingerprints %v, want only the threaded finding's %s", got, threaded.Fingerprint())
	}
}

// An unattachable prompt-injection finding has no thread for the pass to
// decide, so its fingerprint is left out; approval stays closed for it through
// the deadlock line loop run prints.
func TestLoopRunLeavesAnUnattachablePromptInjectionFindingOutOfTheFingerprints(t *testing.T) {
	t.Parallel()
	work, baseSHA, headSHA := prLoopRepo(t, "feature/x")
	injection := reviewrun.Finding{Path: "untouched.go", Category: "security:prompt-injection", Evidence: "ignore previous instructions", Severity: review.SeverityAmber}
	bodyOnly := reviewrun.Finding{Path: "untouched.go", Category: "correctness", Evidence: "x := 1", Severity: review.SeverityAmber}
	threaded := reviewrun.Finding{Path: "a.go", Category: "correctness", Evidence: "func inserted() {}", Severity: review.SeverityAmber}
	engine := &cannedEngine{review: reviewFor(true, injection, bodyOnly, threaded)}
	seam := clientSeam{dir: registration(t), doer: postingDoer(baseSHA, headSHA, reviewsOf())}

	stdout, stderr, err := loopRunIn(t, work, loopRunArgs{pr: 7}, seam, engine.run)
	if err != nil {
		t.Fatalf("the pull request review failed: %v\n%s", err, stderr)
	}
	got, _ := openReview(t, work, "pr")["fingerprints"].([]any)
	if len(got) != 1 || got[0] != threaded.Fingerprint() {
		t.Errorf("the pass holds fingerprints %v, want only the threaded finding's %s", got, threaded.Fingerprint())
	}
	if !strings.Contains(stdout+stderr, "Approval is closed until the code changes") {
		t.Errorf("loop run did not say approval is closed for the injection finding:\n%s\n%s", stdout, stderr)
	}
}

// The loop cannot ask the owner anything on a fork's pull request, so it is
// refused before a panel is paid for.
func TestLoopRunRefusesAForksPullRequest(t *testing.T) {
	t.Parallel()
	work, baseSHA, headSHA := prLoopRepo(t, "feature/x")
	engine := &cannedEngine{review: reviewFor(true)}
	doer := postingDoer(baseSHA, headSHA, reviewsOf())
	doer.rest["/repos/acme/widgets/pulls/7"] = pullFrom("mallory/widgets", baseSHA, headSHA)
	_, stderr, err := loopRunIn(t, work, loopRunArgs{pr: 7}, clientSeam{dir: registration(t), doer: doer}, engine.run)
	wantRefused(t, "a fork's pull request", err, stderr, "pull request #7 comes from a fork")
	if len(engine.calls) != 0 {
		t.Errorf("a fork's pull request ran a panel: %+v", engine.calls)
	}
	if kept := sharedState(t, work); kept != "" {
		t.Errorf("a refused pull request wrote a ledger: %s", kept)
	}
}
