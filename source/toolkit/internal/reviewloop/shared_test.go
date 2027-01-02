package reviewloop

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"

	"github.com/pedromvgomes/agentic-toolkit/internal/loopstate"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

func (r *repo) onPR(max int) result {
	r.t.Helper()
	return r.run(func(o Options) (int, error) {
		return Begin(o, BeginOptions{Phase: "pr", Step: "pass", Max: max, MaxGiven: true})
	})
}

// mustBeginPR opens a pass of the pr phase and returns what begin printed.
func (r *repo) mustBeginPR() map[string]any {
	r.t.Helper()
	res := r.onPR(DefaultMax)
	if res.code != 0 || res.stderr != "" {
		r.t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	return res.out(r.t)
}

func (r *repo) prStatus() map[string]any {
	r.t.Helper()
	res := r.run(func(o Options) (int, error) { return Status(o, "pr") })
	if res.code != 0 {
		r.t.Fatalf("status exited %d:\n%s", res.code, res.stderr)
	}
	return res.out(r.t)
}

func (r *repo) raisePR(max int) result {
	r.t.Helper()
	return r.run(func(o Options) (int, error) { return Raise(o, RaiseOptions{Phase: "pr", Max: max}) })
}

// recordPR records the open pass of the pr phase at HEAD with the commits given.
func (r *repo) recordPR(commits ...string) {
	r.t.Helper()
	l, lost, err := Load(r.dir, "pr")
	if err != nil || l == nil {
		r.t.Fatalf("the ledger did not load: %v %q", err, lost)
	}
	defer l.Release()
	l.AppendPass(Step{HeadAfter: r.head(), Commits: commits}, nil, "")
	l.ClearOpen()
	if err := l.Save(); err != nil {
		r.t.Fatal(err)
	}
}

// putState replaces the state every clone reads.
// state is feat's state on the shared branch.
func (r *repo) state() []byte {
	r.t.Helper()
	data, found, err := loopstate.Open(reviewgit.Repo{Dir: r.dir}).Read("feat")
	if err != nil || !found {
		r.t.Fatalf("feat's state: %v, %v", found, err)
	}
	return data
}

func (r *repo) putState(body string) {
	r.t.Helper()
	s := loopstate.Open(reviewgit.Repo{Dir: r.dir})
	if _, _, err := s.Read("feat"); err != nil {
		r.t.Fatal(err)
	}
	if err := s.Write("feat", []byte(body)); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) unreachable() {
	r.t.Helper()
	r.git("remote", "set-url", "origin", "file://"+filepath.Join(r.dir, "none.git"))
}

// Two clones take turns on one loop, and each reads what the other recorded. The
// local phase of either stays its own.
func TestTwoClonesAlternateOnOneLoop(t *testing.T) {
	r := newRepo(t)
	other := r.clone(r.share())
	r.mustBegin("pass")

	base := r.head()
	r.mustBeginPR()
	one := r.commit("a.go", 1)
	r.push()
	r.recordPR(one)
	if !reflect.DeepEqual(r.prStatus(), other.prStatus()) {
		t.Errorf("the clones read\n%v\n%v", r.prStatus(), other.prStatus())
	}

	other.git("pull", "--quiet", "origin", "feat")
	wantFields(t, "the second clone's begin", other.mustBeginPR(),
		map[string]any{"ledger_state": "resumed", "review_base": base, "pass_number": float64(2)})
	other.recordPR()
	status := r.prStatus()
	wantFields(t, "the first clone's status", status, map[string]any{"ledger": "agtk-state:loops/feat/pr.json"})
	if !reflect.DeepEqual(status, other.prStatus()) {
		t.Errorf("the clones read\n%v\n%v", status, other.prStatus())
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(r.ledgerFile()), "pr.json")); !os.IsNotExist(err) {
		t.Errorf("a local copy of the pr ledger was kept: %v", err)
	}
	res := other.run(func(o Options) (int, error) { return Status(o, "local") })
	wantFields(t, "the second clone's local phase", res.out(t), map[string]any{"ledger_state": "absent"})
}

// Status and raise ask only that the branch is checked out: a clone behind it
// reads the loop as it is, commits it does not have included.
func TestACloneBehindTheBranchReadsAndRaisesTheLoop(t *testing.T) {
	r := newRepo(t)
	remote := r.share()
	behind := r.clone(remote)
	refs := behind.git("for-each-ref", "refs/heads", "refs/remotes/origin/feat")
	if res := r.onPR(1); res.code != 0 {
		t.Fatal(res.stderr)
	}
	one := r.commit("a.go", 1)
	r.push()
	r.recordPR(one)

	if got := behind.prStatus(); got["next"] != "capped" || !reflect.DeepEqual(got, r.prStatus()) {
		t.Errorf("the clone behind reads\n%v, want\n%v", got, r.prStatus())
	}
	if res := behind.raisePR(3); res.code != 0 {
		t.Fatalf("raise from a clone behind exited %d:\n%s", res.code, res.stderr)
	}
	wantFields(t, "the raised phase", r.prStatus(), map[string]any{"max": float64(3), "next": "review"})
	if got := behind.git("for-each-ref", "refs/heads", "refs/remotes/origin/feat"); got != refs {
		t.Errorf("the clone's refs moved from\n%s\nto\n%s", refs, got)
	}
}

// A step of the pr phase begins only at the branch's head on GitHub, so nothing it
// records names a commit another clone cannot fetch.
func TestAPullRequestStepBeginsOnlyAtTheHeadOnGitHub(t *testing.T) {
	r := newRepo(t)
	r.git("remote", "add", "origin", "file://"+r.dir)
	r.git("checkout", "--quiet", "-b", "new")
	r.git("branch", "--quiet", "-D", "feat")
	bare := filepath.Join(t.TempDir(), "remote.git")
	r.git("init", "--quiet", "--bare", bare)
	r.git("remote", "set-url", "origin", "file://"+bare)
	wantFailure(t, "a branch never pushed", r.onPR(5), "refused: push first: new is not on GitHub\n")
	r.git("checkout", "--quiet", "-b", "feat")
	r.push()

	behind, diverged := r.clone(bare), r.clone(bare)
	tip := r.head()
	unpushed := r.commit("a.go", 1)
	wantFailure(t, "an unpushed commit", r.onPR(5),
		"refused: push first: feat is at "+tip[:12]+" on GitHub, and HEAD is "+unpushed[:12]+"\n")
	r.push()
	wantFailure(t, "a clone behind", behind.onPR(5),
		"refused: pull first: feat is at "+unpushed[:12]+" on GitHub, and HEAD is "+tip[:12]+"\n")
	own := diverged.commit("a.go", 2)
	_, res := diverged.openPR(func(string) error { t.Error("the pull request was read"); return nil })
	wantFailure(t, "a diverged clone's review", res,
		"refused: pull first: feat is at "+unpushed[:12]+" on GitHub, and HEAD is "+own[:12]+"\n")
	if got := r.git("ls-remote", "origin", loopstate.Branch); got != "" {
		t.Errorf("a refused step wrote state: %s", got)
	}
}

// A clone that pushes and records a step while another begins one keeps its
// ledger: the one beginning is told to pull, and replaces nothing.
func TestAStepRecordedWhileAnotherCloneBeginsIsKept(t *testing.T) {
	r := newRepo(t)
	remote := r.share()
	other := r.clone(remote)
	other.mustBeginPR()
	other.recordPR()
	refs := func() string {
		return "update refs/heads/feat " + r.git("-C", remote, "rev-parse", "feat") +
			"\nupdate refs/heads/" + loopstate.Branch + " " + r.git("-C", remote, "rev-parse", loopstate.Branch) + "\n"
	}
	before := refs()
	pushed := other.commit("a.go", 1)
	other.push()
	other.mustBeginPR()
	other.recordPR()
	after, recorded := refs(), other.state()

	// This git applies the moves of the remote's refs once, after the first read
	// of either branch has been answered.
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if real, err = filepath.EvalSymlinks(real); err != nil {
		t.Fatal(err)
	}
	bin, moves := t.TempDir(), filepath.Join(t.TempDir(), "moves")
	script := `#!/bin/sh
"` + real + `" "$@"
code=$?
case "$*" in
*ls-remote*refs/heads/feat*|*fetch*` + loopstate.Branch + `*)
	if [ ! -e "` + moves + `.done" ]; then
		: >"` + moves + `.done"
		"` + real + `" -C "` + remote + `" update-ref --stdin <"` + moves + `"
	fi ;;
esac
exit $code
`
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil { // #nosec G306 -- the test runs it
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	onNextRead := func(refs string) {
		if err := os.WriteFile(moves, []byte(refs), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(moves + ".done"); err != nil {
			t.Fatal(err)
		}
	}

	for name, begin := range map[string]func() result{
		"begin":  func() result { return r.onPR(DefaultMax) },
		"review": func() result { _, res := r.openPR(nil); return res },
	} {
		onNextRead(before)
		r.git("ls-remote", "origin", "refs/heads/feat")
		onNextRead(after)
		wantFailure(t, name, begin(),
			"refused: pull first: feat is at "+pushed[:12]+" on GitHub, and HEAD is "+r.head()[:12]+"\n")
		if got := r.state(); !bytes.Equal(got, recorded) {
			t.Errorf("%s replaced the other clone's ledger with\n%s", name, got)
		}
	}
}

func (r *repo) openPR(ready func(string) error) (Pass, result) {
	r.t.Helper()
	var p Pass
	return p, r.run(func(o Options) (int, error) {
		var code int
		var err error
		p, code, err = OpenReview(o, "pr", ready)
		return code, err
	})
}

// A save over what another machine wrote is refused and says how to go on.
func TestAStaleSaveIsRefusedAndTheOtherMachinesStays(t *testing.T) {
	r := newRepo(t)
	other := r.clone(r.share())
	r.mustBeginPR()
	l, _, err := Load(r.dir, "pr")
	if err != nil || l == nil {
		t.Fatalf("the ledger did not load: %v", err)
	}
	defer l.Release()
	if res := other.raisePR(7); res.code != 0 {
		t.Fatal(res.stderr)
	}
	l.AppendPass(Step{HeadAfter: r.head()}, nil, "")
	l.ClearOpen()
	var said bytes.Buffer
	code, err := ledgerdoc.Finish(&said, l.Save())
	if code != 1 || err != nil || !strings.HasSuffix(said.String(), ": run `agtk code-review loop status --phase pr` and go on from what it answers\n") {
		t.Errorf("a stale save = %d, %v: %s", code, err, said.String())
	}
	wantFields(t, "the phase", other.prStatus(), map[string]any{"max": float64(7), "next": "open"})
}

// A remote that cannot be reached stops every command with the reason, and none
// of them takes the phase for one with no ledger.
func TestAnUnreachableRemoteStopsEveryCommand(t *testing.T) {
	r := newRepo(t)
	r.share()
	r.mustBeginPR()
	pass := Pass{Branch: "feat", Number: 1}
	r.unreachable()
	for name, run := range map[string]func(Options) (int, error){
		"status": func(o Options) (int, error) { return Status(o, "pr") },
		"begin":  func(o Options) (int, error) { return Begin(o, BeginOptions{Phase: "pr", Step: "pass", Max: 5}) },
		"raise":  func(o Options) (int, error) { return Raise(o, RaiseOptions{Phase: "pr", Max: 7}) },
		"open":   func(o Options) (int, error) { _, code, err := OpenReview(o, "pr", nil); return code, err },
		"record": func(o Options) (int, error) { return RecordReview(o, "pr", pass, Reviewed{Head: r.head()}) },
		"carry":  func(o Options) (int, error) { return ledgerdoc.Finish(o.Stderr, CarryIn(o.Dir, "feat", nil)) },
	} {
		var stdout, stderr bytes.Buffer
		code, err := run(Options{Dir: r.dir, Stdout: &stdout, Stderr: &stderr})
		said := stderr.String()
		if err != nil {
			said += err.Error()
		}
		if code == 0 && err == nil || stdout.Len() > 0 || !strings.Contains(said, "none.git") {
			t.Errorf("%s with no remote = %d, %v\n%s%s", name, code, err, stdout.String(), said)
		}
	}
}

// A shallow clone lacks commits the loop recorded and the branch still has: it
// resumes the loop, and fails when it cannot learn whether they are there.
func TestAShallowCloneResumesTheLoop(t *testing.T) {
	r := newRepo(t)
	remote := r.share()
	r.mustBeginPR()
	r.recordPR()
	for n := 1; n <= 3; n++ {
		r.commit("a.go", n)
	}
	r.push()

	cut := r.clone(remote, "--depth", "1")
	cut.unreachable()
	res := cut.run(func(o Options) (int, error) { return Status(o, "pr") })
	if res.code != 1 || res.stdout != "" || !strings.Contains(res.stderr, "none.git") {
		t.Errorf("a shallow clone that cannot fetch exited %d:\n%s%s", res.code, res.stdout, res.stderr)
	}
	cut.git("remote", "set-url", "origin", "file://"+remote)
	wantFields(t, "begin", cut.mustBeginPR(), map[string]any{"ledger_state": "resumed", "pass_number": float64(2)})
}

// A rewritten branch restarts the loop and says why. What the local phase left
// open is of the change, not of the rewritten commits, and stays.
func TestARewrittenBranchRestartsTheLoop(t *testing.T) {
	r := newRepo(t)
	r.share()
	if err := CarryIn(r.dir, "feat", []OpenFinding{{Fingerprint: "fp-1", Outcome: OpenCarried, Redesigned: "abc"}}); err != nil {
		t.Fatal(err)
	}
	r.mustBeginPR()
	r.recordPR()
	was := r.head()
	r.git("commit", "--quiet", "--amend", "-m", "reworded")
	r.push()

	reason := "its last recorded head " + was[:12] + " is not in this branch's history"
	wantFields(t, "status", r.prStatus(), map[string]any{"ledger_state": "lost", "lost_reason": reason})
	wantFields(t, "begin", r.mustBeginPR(), map[string]any{"ledger_state": "lost", "lost_reason": reason, "pass_number": float64(1)})
	l, _, err := Load(r.dir, "pr")
	if err != nil || l == nil {
		t.Fatalf("the restarted ledger did not load: %v", err)
	}
	if got := l.CarriedFrom("fp-1"); got != "abc" {
		t.Errorf("the carried finding's chain is %q after the restart", got)
	}
	if found, _ := filepath.Glob(filepath.Join(filepath.Dir(r.ledgerFile()), "*lost*")); len(found) != 0 {
		t.Errorf("a pr ledger was set aside in this clone: %v", found)
	}
}

// State nothing can parse is lost and starts over, and never reads as absent.
func TestStateThatCannotBeParsedIsLost(t *testing.T) {
	r := newRepo(t)
	r.share()
	for _, body := range []string{"not json", "", `{"version": 1}`} {
		r.putState(body)
		got := r.prStatus()
		if reason, _ := got["lost_reason"].(string); got["ledger_state"] != "lost" || !strings.HasPrefix(reason, "unreadable: ") {
			t.Errorf("state %q reads as %v", body, got)
		}
	}
	wantFields(t, "begin", r.mustBeginPR(), map[string]any{"ledger_state": "lost", "pass_number": float64(1)})
	wantFields(t, "the restarted phase", r.prStatus(), map[string]any{"next": "open"})
}

// What the local phase left open reaches the pr phase's ledger with every earlier
// attempt, and a clone that has no local ledger reads it. The cap is begin's to
// set all the same, once.
func TestWhatTheLocalPhaseLeftOpenReachesEveryClone(t *testing.T) {
	r := newRepo(t)
	other := r.clone(r.share())
	tried := obj{"pass": int64(1), "fingerprint": "fp-0", "outcome": "fixed", "commit": r.head()}
	open := []OpenFinding{
		{Fingerprint: "fp-1", Outcome: OpenCarried, Reason: "no design closed it", Finding: obj{"path": "a.go"}, Chain: []obj{tried}, Redesigned: "abcabcabcabc"},
		{Fingerprint: "fp-2", Outcome: OpenUndecided},
	}
	for range 2 {
		if err := CarryIn(r.dir, "feat", open); err != nil {
			t.Fatal(err)
		}
	}
	got := other.prStatus()
	wantFields(t, "the second clone's status", got, map[string]any{"ledger_state": "unbegun", "next": "review", "carried_in": []any{
		map[string]any{"fingerprint": "fp-1", "outcome": "carried", "reason": "no design closed it", "finding": map[string]any{"path": "a.go"},
			"tried":            []any{map[string]any{"pass": float64(1), "fingerprint": "fp-0", "outcome": "fixed", "commit": r.head()}},
			"redesigned_chain": "abcabcabcabc"},
		map[string]any{"fingerprint": "fp-2", "outcome": "undecided", "reason": "", "finding": nil, "tried": []any{}},
	}})
	l, _, err := Load(other.dir, "pr")
	if err != nil || l == nil {
		t.Fatalf("the second clone reads no ledger: %v", err)
	}
	for fp, want := range map[string]string{"fp-1": "abcabcabcabc", "fp-2": "", "fp-3": ""} {
		if got := l.CarriedFrom(fp); got != want {
			t.Errorf("%s was carried from %q, want %q", fp, got, want)
		}
	}

	wantFailure(t, "a cap no phase takes", other.onPR(Cap+1), "refused: --max must be between 1 and 10\n")
	if res := other.onPR(8); res.code != 0 {
		t.Fatal(res.stderr)
	}
	wantFields(t, "the begun phase", r.prStatus(), map[string]any{"max": float64(8), "next": "open"})
	if err := CarryIn(r.dir, "feat", []OpenFinding{{Fingerprint: "fp-4", Outcome: OpenUnfixed}}); err != nil {
		t.Fatal(err)
	}
	after := r.prStatus()
	wantFields(t, "a phase carried into while open", after, map[string]any{"max": float64(8), "next": "open"})
	if held := after["carried_in"].([]any); len(held) != 3 {
		t.Errorf("a later carry left %v", held)
	}
}

// Untracked files are those of one machine, so only the local ledger names them.
func TestThePullRequestStepNamesNoUntrackedFile(t *testing.T) {
	r := newRepo(t)
	r.share()
	r.writeFile("notes.txt", "mine\n")
	r.mustBeginPR()
	r.mustBegin("pass")
	for phase, want := range map[string]int{"pr": 0, "local": 1} {
		l, _, err := Load(r.dir, phase)
		if err != nil || l == nil {
			t.Fatalf("%s: the ledger did not load: %v", phase, err)
		}
		if open, _ := l.Open(); len(open.Untracked) != want || l.Shared() != (phase == "pr") {
			t.Errorf("the %s step holds the untracked files %v, want %d; shared: %v", phase, open.Untracked, want, l.Shared())
		}
		l.Release()
	}
}

// What keeps the phase from being placed is returned, and is never taken for a
// branch that moved.
func TestAPhaseThatCannotBePlacedFails(t *testing.T) {
	r := newRepo(t)
	r.share()
	r.mustBeginPR()
	r.recordPR()
	l, _, err := Load(r.dir, "pr")
	if err != nil || l == nil {
		t.Fatalf("the ledger did not load: %v", err)
	}
	if err := l.Current(); err != nil {
		t.Errorf("a clone at the branch's head is refused: %v", err)
	}
	l.doc["bad"] = func() {}
	if err := l.Save(); err == nil {
		t.Error("a ledger that is no JSON was saved")
	}

	r.git("push", "--quiet", "origin", "--delete", "feat")
	res := r.run(func(o Options) (int, error) { return Status(o, "pr") })
	wantFailure(t, "the status of a branch that left GitHub", res, "refused: push first: feat is not on GitHub\n")

	r.push()
	r.git("update-ref", "-d", "refs/heads/feat")
	if res := r.onPR(5); res.code != 1 || !strings.Contains(res.stderr, "git rev-parse HEAD") {
		t.Errorf("begin with no commit checked out exited %d:\n%s", res.code, res.stderr)
	}
	if _, err := homeOf(reviewgit.Repo{Dir: t.TempDir()}, "feat", "local"); err == nil {
		t.Error("a ledger was placed outside a repository")
	}
	if err := CarryIn(t.TempDir(), "feat", nil); err == nil {
		t.Error("findings were carried into a directory that is no repository")
	}
}
