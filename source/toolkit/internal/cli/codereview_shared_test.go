package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// lockState has work's remote refuse every save of the pr phase's ledger until the
// function returned is called.
func lockState(t *testing.T, work string) (unlock func()) {
	t.Helper()
	remote := loopGit(t, work, "remote", "get-url", "--push", "origin")
	hook := filepath.Join(loopGit(t, remote, "rev-parse", "--path-format=absolute", "--git-common-dir"), "hooks", "pre-receive")
	if err := os.MkdirAll(filepath.Dir(hook), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho the state is locked >&2\nexit 1\n"), 0o700); err != nil { // #nosec G306 -- git runs only an executable hook
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(hook); err != nil {
			t.Fatal(err)
		}
	}
}

// otherMachine is a second clone of l's remote with the pull request's branch
// checked out, which holds no local ledger.
func (l *localPhase) otherMachine() string {
	l.t.Helper()
	work := l.t.TempDir()
	loopGit(l.t, work, "init", "--quiet", "-b", "feature/x")
	remote, address := loopGit(l.t, l.work, "remote", "get-url", "--push", "origin"), loopGit(l.t, l.work, "config", "remote.origin.url")
	for _, set := range [][2]string{{"user.email", "test@example.invalid"}, {"user.name", "Test"}, {"commit.gpgsign", "false"},
		{"remote.origin.url", address}, {"remote.origin.pushurl", remote}, {"url." + remote + ".insteadOf", address}} {
		loopGit(l.t, work, "config", set[0], set[1])
	}
	loopGit(l.t, work, "fetch", "--quiet", "origin", "feature/x")
	loopGit(l.t, work, "reset", "--quiet", "--hard", "FETCH_HEAD")
	return work
}

// A pr ledger that cannot be written stops the review before it is posted: the
// findings stay with the local phase, and the next run posts them once. Every
// clone then reads each finding with its chain.
func TestCarriedFindingsReachTheSharedLedgerBeforeTheyArePosted(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	one, two, three := bug(4, "one"), bug(4, "two"), bug(4, "three")
	first := l.fix(1, one)
	l.fix(2, two)
	l.pass([]reviewrun.Finding{three}, decided(three, map[string]any{"outcome": "carried", "redesign": true, "reason": "no design closed it"}))

	unlock := lockState(t, l.work)
	posts := &capturingDoer{next: postingDoer(l.base, l.headSHA, reviewsOf())}
	_, out, err := reviewWith(t, l.work, reviewTarget{pr: 7}, runFlags{}, clientSeam{dir: registration(t), doer: posts},
		&cannedEngine{review: reviewFor(true)})
	if err == nil || !strings.Contains(err.Error(), "the review was not posted to acme/widgets#7") || !strings.Contains(err.Error(), "the state is locked") {
		t.Errorf("a ledger that cannot be written gave %v", err)
	}
	if len(posts.bodies) != 0 || !strings.Contains(out, three.Fingerprint()) {
		t.Errorf("the review was posted %d times, want none, and shown:\n%s", len(posts.bodies), out)
	}
	if got, _ := l.carries(false); len(got) != 1 {
		t.Errorf("the local phase carries %v after a review that was not posted", got)
	}

	unlock()
	wantPosted(t, "the next run", l.review(false), three)
	if got, _ := l.carries(false); len(got) != 0 {
		t.Errorf("the local phase still carries %v", got)
	}

	other := l.otherMachine()
	ledger, lost, err := reviewloop.Load(other, "pr")
	if err != nil || ledger == nil {
		t.Fatalf("another machine reads no ledger: %v %q", err, lost)
	}
	defer ledger.Release()
	if got := ledger.CarriedFrom(three.Fingerprint()); got != first[:12] {
		t.Errorf("another machine reads chain %q, want %s", got, first[:12])
	}
	carried, _ := storedLedger(t, other, "pr")["carried_in"].([]any)
	if len(carried) != 1 || len(carried[0].(map[string]any)["tried"].([]any)) != 2 {
		t.Errorf("another machine reads the carried findings %v, want one with two attempts", carried)
	}
}

// A run that posts nothing writes no finding where others read it.
func TestARunThatPostsNothingWritesNoSharedLedger(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	f := bug(4, "unfixed")
	l.pass([]reviewrun.Finding{f}, decided(f, nil))
	seam := clientSeam{dir: registration(t), doer: postingDoer(l.base, l.headSHA, reviewsOf())}
	if _, _, err := reviewWith(t, l.work, reviewTarget{pr: 7}, runFlags{noPost: true}, seam, &cannedEngine{review: reviewFor(true)}); err != nil {
		t.Fatal(err)
	}
	if kept := sharedState(t, l.work); kept != "" {
		t.Errorf("a run that posted nothing wrote %s", kept)
	}
}

// lockingDoer has the remote refuse the ledger once the review is posted.
type lockingDoer struct {
	next githubapp.Doer
	lock func()
}

func (d *lockingDoer) Do(req *http.Request) (*http.Response, error) {
	res, err := d.next.Do(req)
	if req.Method == http.MethodPost && req.URL.Path == "/repos/acme/widgets/pulls/7/reviews" {
		d.lock()
	}
	return res, err
}

// A review that was posted and could not be recorded leaves its pass open. The next
// run takes the review the head carries: nothing is posted again, no panel runs,
// and what the local phase left open is in the ledger.
func TestAReviewPostedAndNotRecordedIsRecordedByTheNextRun(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	f := bug(4, "unfixed")
	l.pass([]reviewrun.Finding{f}, decided(f, nil))
	var unlock func()
	posts := &capturingDoer{next: &lockingDoer{next: postingDoer(l.base, l.headSHA, reviewsOf()), lock: func() { unlock = lockState(t, l.work) }}}
	engine := &cannedEngine{review: reviewFor(true)}
	_, stderr, err := loopRunIn(t, l.work, loopRunArgs{pr: 7}, clientSeam{dir: registration(t), doer: posts}, engine.run)
	if err == nil || len(posts.bodies) != 1 || !strings.Contains(stderr, "the state is locked") {
		t.Fatalf("a review whose record failed: %v, posted %d times\n%s", err, len(posts.bodies), stderr)
	}
	unlock()
	if reviewed := openReview(t, l.work, "pr"); reviewed != nil {
		t.Fatalf("the refused save is in the ledger: %v", reviewed)
	}

	again := &capturingDoer{next: postingDoer(l.base, l.headSHA, reviewedBy(l.headSHA, true))}
	if _, stderr, err := loopRunIn(t, l.work, loopRunArgs{pr: 7}, clientSeam{dir: registration(t), doer: again}, engine.run); err != nil {
		t.Fatalf("the next run failed: %v\n%s", err, stderr)
	}
	if len(again.bodies) != 0 || len(engine.calls) != 1 {
		t.Errorf("the next run posted %d reviews over %d panels, want none over the first run's", len(again.bodies), len(engine.calls))
	}
	if reviewed := openReview(t, l.work, "pr"); reviewed["already_reviewed"] != true || reviewed["head"] != l.headSHA {
		t.Errorf("the next run recorded %v", reviewed)
	}
	if carried, _ := storedLedger(t, l.work, "pr")["carried_in"].([]any); len(carried) != 1 {
		t.Errorf("the ledger holds the carried findings %v, want one", carried)
	}
}

// A clone behind the branch is told to pull before a panel is paid for, and
// before the pull request is read.
func TestLoopRunRefusesACloneBehindTheBranch(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	behind := l.otherMachine()
	was := l.headSHA
	now := l.commit(1)
	engine := &cannedEngine{review: reviewFor(true)}
	_, stderr, err := loopRunIn(t, behind, loopRunArgs{pr: 7}, clientSeam{dir: registration(t), doer: stubDoer{}}, engine.run)
	wantRefused(t, "a clone behind the branch", err, stderr, "pull first: feature/x is at "+now[:12]+" on GitHub, and HEAD is "+was[:12])
	if len(engine.calls) != 0 {
		t.Errorf("a clone behind the branch ran a panel: %+v", engine.calls)
	}
}
