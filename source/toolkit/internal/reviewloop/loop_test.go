package reviewloop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A ledger is keyed by branch, so a checkout on no branch has none to keep.
// A command given nowhere to write still reports its refusal by its status.
func TestADetachedHeadHasNoLedger(t *testing.T) {
	r := newRepo(t)
	r.git("checkout", "--quiet", "--detach")
	wantFailure(t, "path on a detached HEAD", r.run(func(o Options) (int, error) { return Path(o, "local") }),
		"refused: HEAD is detached: the ledger is keyed by branch\n")
	if code, err := Path(Options{Dir: r.dir}, "local"); code != 1 || err != nil {
		t.Errorf("path with no streams on a detached HEAD = %d, %v", code, err)
	}
	r.git("checkout", "--quiet", "feat")
	if code, err := Path(Options{Dir: r.dir}, "local"); code != 0 || err != nil {
		t.Errorf("path with no streams = %d, %v", code, err)
	}
}

func TestPathPrintsTheLedgerUnderTheGitDirectory(t *testing.T) {
	r := newRepo(t)
	res := r.run(func(o Options) (int, error) { return Path(o, "pr") })
	want := filepath.Join(r.dir, ".git", "agtk-review-ledger", "feat", "pr.json") + "\n"
	if res.code != 0 || res.stdout != want || res.stderr != "" {
		t.Errorf("path = %d %q %q, want %q", res.code, res.stdout, res.stderr, want)
	}
}

// failingWriter refuses every write.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("the pipe is closed") }

// A command that cannot write what it found fails with the write's error, not
// with a status a loop would read as a step that held.
func TestACommandThatCannotWriteFails(t *testing.T) {
	r := newRepo(t)
	for name, run := range map[string]func(Options) (int, error){
		"path":   func(o Options) (int, error) { return Path(o, "local") },
		"status": func(o Options) (int, error) { return Status(o, "local") },
		"begin":  func(o Options) (int, error) { return Begin(o, BeginOptions{Phase: "local", Step: "pass", Max: Cap}) },
	} {
		code, err := run(Options{Dir: r.dir, Stdout: failingWriter{}})
		if code != 0 || err == nil || err.Error() != "the pipe is closed" {
			t.Errorf("%s with a closed stdout = %d, %v", name, code, err)
		}
	}
}

func TestStatusReportsAnAbsentLedgerAsAPhaseToReview(t *testing.T) {
	r := newRepo(t)
	wantFields(t, "status", r.status(), map[string]any{"ledger_state": "absent", "lost_reason": nil,
		"next": "review", "base": nil, "passes": 0.0, "ledger": r.ledgerFile()})
}

// A ledger the loop cannot read is set aside rather than trusted: status
// says why, and begin moves it out of the way and starts again.
func TestAnUnreadableLedgerIsSetAside(t *testing.T) {
	for _, c := range []struct{ name, body, reason string }{
		{"not JSON", "{", "unreadable: unexpected EOF"},
		{"wrong shape", `{"version": 1}`, "unreadable: the ledger has no 'phase'"},
		{"not a ledger", `[]`, "unreadable: the ledger is a list, not an object"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.writeFile(".git/agtk-review-ledger/feat/local.json", c.body)
			wantFields(t, "status", r.status(), map[string]any{"ledger_state": "lost", "lost_reason": c.reason, "next": "review"})
			out := r.mustBegin("pass")
			wantFields(t, "begin", out, map[string]any{"ledger_state": "lost", "lost_reason": c.reason, "pass_number": 1.0})
			lost, _ := filepath.Glob(r.ledgerFile() + ".lost-*")
			if len(lost) != 1 {
				t.Errorf("the unreadable ledger was not set aside: %v", lost)
			}
		})
	}
	r := newRepo(t)
	if err := os.MkdirAll(r.ledgerFile(), 0o750); err != nil {
		t.Fatal(err)
	}
	if st := r.status(); !strings.HasPrefix(fmt.Sprint(st["lost_reason"]), "unreadable: read ") {
		t.Errorf("status of a ledger that is a directory = %v", st)
	}
}

func TestBeginRefusesWhatItCannotOpen(t *testing.T) {
	r := newRepo(t)
	for _, max := range []int{-1, Cap + 1} {
		wantFailure(t, fmt.Sprintf("a cap of %d", max), r.begin(BeginOptions{Max: max}),
			"refused: --max must be between 1 and 5\n")
	}
	wantFailure(t, "a check before any pass", r.begin(BeginOptions{Step: "check"}),
		"refused: the phase is review; the check begins only when it is check\n")
	wantFailure(t, "a resume with nothing open", r.begin(BeginOptions{Resume: true}),
		"refused: no step is open to resume; the phase is review\n")
	r.writeFile("a.go", "changed\n")
	wantFailure(t, "a begin over a modified file", r.begin(BeginOptions{}),
		"refused: tracked files are modified: commit before a step begins, so every change in it is a commit\n")
	if _, err := os.Stat(r.ledgerFile()); !os.IsNotExist(err) {
		t.Errorf("a refused begin wrote a ledger: %v", err)
	}
}

// The cap is read when the ledger is created, at either end of its range.
func TestBeginTakesACapFromOneToFive(t *testing.T) {
	for _, max := range []int{1, Cap} {
		r := newRepo(t)
		res := r.begin(BeginOptions{Max: max})
		if res.code != 0 {
			t.Fatalf("a cap of %d was refused:\n%s", max, res.stderr)
		}
		wantFields(t, "begin", res.out(t), map[string]any{"max": float64(max), "phase": "local", "branch": "feat",
			"ledger_state": "created", "step_state": "opened", "pass_number": 1.0, "review_base": nil,
			"reopened": false, "passes": 0.0, "dismissals_unchecked": 0.0, "next": "open", "step": "pass",
			"head_moved": false, "began_at": r.head()})
	}
}

// An open step is resumed, not reopened: the same step at the same HEAD, or
// with --resume past the commits it made since.
func TestAnOpenStepIsResumed(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	if _, ok := r.ledger()["open"].(map[string]any)["resumed"]; ok {
		t.Error("a step that was only opened is marked resumed")
	}
	out := r.mustBegin("pass")
	wantFields(t, "a second begin of the open pass", out, map[string]any{"step_state": "resumed",
		"ledger_state": "resumed", "pass_number": 1.0, "review_base": nil})
	if _, ok := r.ledger()["open"].(map[string]any)["resumed"]; !ok {
		t.Error("the resumed step does not record when it was resumed")
	}
	wantFailure(t, "the check while a pass is open", r.begin(BeginOptions{Step: "check"}),
		"refused: a pass step is open and recorded nothing; begin that step, not a check\n")

	start := r.head()
	r.commit("a.go", 1)
	wantFailure(t, "a begin after HEAD moved", r.begin(BeginOptions{}),
		"refused: a pass step is open and HEAD has moved since it began at "+start[:12]+": begin --step pass "+
			"--resume to keep its start, so the commits made since are accounted for when it is recorded\n")
	res := r.begin(BeginOptions{Resume: true})
	if res.code != 0 {
		t.Fatalf("a resume after HEAD moved exited %d:\n%s", res.code, res.stderr)
	}
	wantFields(t, "a resume after HEAD moved", res.out(t), map[string]any{"step_state": "resumed", "began_at": start, "head_moved": true})
	wantFields(t, "status", r.status(), map[string]any{"next": "open", "step": "pass", "head_moved": true, "began_at": start})

	// The branch is replaced by one that shares no history with the step's
	// start; the ledger has recorded no step, so it is still read.
	r.git("checkout", "--quiet", "--orphan", "other")
	r.commit("a.go", 3)
	r.git("branch", "--quiet", "-f", "feat", "HEAD")
	r.git("checkout", "--quiet", "feat")
	wantFailure(t, "a resume of a step whose start left the history", r.begin(BeginOptions{Resume: true}),
		"refused: the open pass step began at "+start[:12]+", which is not in this branch's history; "+
			"the commits it made cannot be accounted for\n")
}

// A git call that fails refuses the command, naming the call and git's own
// complaint.
func TestAFailingGitCallRefusesTheCommand(t *testing.T) {
	r := newRepo(t)
	r.git("checkout", "--quiet", "--orphan", "unborn")
	r.git("rm", "--quiet", "-r", "--cached", ".")
	if err := os.Remove(filepath.Join(r.dir, "a.go")); err != nil {
		t.Fatal(err)
	}
	res := r.begin(BeginOptions{})
	if res.code != 1 || !strings.HasPrefix(res.stderr, "refused: git rev-parse HEAD: fatal: ") || res.stdout != "" {
		t.Errorf("begin on an unborn branch exited %d:\n%s%s", res.code, res.stdout, res.stderr)
	}
}
