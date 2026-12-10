package triagecheck

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// attempt runs f and returns what it printed alongside the error it returned.
func (r *repo) attempt(f func(Options) (int, error)) (result, error) {
	r.t.Helper()
	var stdout, stderr bytes.Buffer
	code, err := f(Options{Dir: r.dir, Stdout: &stdout, Stderr: &stderr})
	return result{code, stdout.String(), stderr.String()}, err
}

func acceptIn(phase, fp string) func(Options) (int, error) {
	return func(o Options) (int, error) { return Accept(o, AcceptOptions{Phase: phase, Fingerprint: fp}) }
}

// unrecordedClaim is a pass's documents claiming fp-1 accepted while the
// owner never recorded it.
func (r *repo) unrecordedClaim() RecordOptions {
	return RecordOptions{Phase: "local",
		Findings: r.doc("review.json", obj{"findings": []any{finding("fp-1", "RED")}}),
		Report:   r.doc("report.json", obj{"entries": []any{acceptance("fp-1", "none")}})}
}

// readOnlyLedgerDir makes the ledger's directory unwritable for the rest of
// the test, so a save into it fails.
func (r *repo) readOnlyLedgerDir() {
	r.t.Helper()
	if os.Geteuid() == 0 {
		r.t.Skip("root writes into a directory whatever its mode")
	}
	dir := filepath.Dir(r.ledgerFile())
	if err := os.Chmod(dir, 0o500); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = os.Chmod(dir, 0o750) })
}

// unbornHead deletes the branch's ref, so HEAD still names the branch and
// the ledger is still found, while git cannot resolve HEAD to a commit.
func (r *repo) unbornHead() {
	r.t.Helper()
	r.git("update-ref", "-d", "refs/heads/feat")
}

// wantGitRefusal fails unless res is the refusal of a git call that could
// not resolve HEAD.
func wantGitRefusal(t *testing.T, what string, res result) {
	t.Helper()
	if res.code != 1 || !strings.HasPrefix(res.stderr, "refused: git rev-parse HEAD: fatal: ") || res.stdout != "" {
		t.Errorf("%s exited %d:\n%s%s", what, res.code, res.stdout, res.stderr)
	}
}

// Every command that writes the ledger is keyed by branch, so on a detached
// HEAD each is refused before it reads or writes anything.
func TestEveryWriterRefusesADetachedHead(t *testing.T) {
	r := newRepo(t)
	r.git("checkout", "--quiet", "--detach")
	const detached = "refused: HEAD is detached: the ledger is keyed by branch\n"
	wantFailure(t, "begin on a detached HEAD", r.begin(BeginOptions{}), detached)
	wantFailure(t, "accept on a detached HEAD", r.run(acceptIn("local", "fp-1")), detached)
	if _, err := os.Stat(filepath.Join(r.dir, ".git", "agtk-review-ledger")); !os.IsNotExist(err) {
		t.Errorf("a refused command wrote under the git directory: %v", err)
	}
}

// A ledger whose lock cannot be opened is neither read nor written: each
// writer fails naming the lock, and no ledger appears.
func TestAWriterThatCannotOpenTheLockFails(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func(r *repo) func(Options) (int, error)
	}{
		{"begin", func(r *repo) func(Options) (int, error) {
			return func(o Options) (int, error) { return Begin(o, BeginOptions{Phase: "local", Step: "pass", Max: Cap}) }
		}},
		{"record", func(r *repo) func(Options) (int, error) {
			return func(o Options) (int, error) { return Record(o, r.unrecordedClaim()) }
		}},
		{"accept", func(r *repo) func(Options) (int, error) { return acceptIn("local", "fp-1") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			if err := os.MkdirAll(r.ledgerFile()+".lock", 0o750); err != nil {
				t.Fatal(err)
			}
			res, err := r.attempt(c.run(r))
			if err == nil || !strings.Contains(err.Error(), "the ledger's lock ") ||
				!strings.Contains(err.Error(), filepath.Join("agtk-review-ledger", "feat", "local.json.lock")) {
				t.Fatalf("%s with a directory at the lock returned %v (exit %d):\n%s", c.name, err, res.code, res.stderr)
			}
			if _, err := os.Stat(r.ledgerFile()); !os.IsNotExist(err) {
				t.Errorf("%s wrote a ledger it held no lock on: %v", c.name, err)
			}
		})
	}
}

// An acceptance whose HEAD git cannot resolve is refused and recorded
// nowhere: a record names the commit it was made at.
func TestAnAcceptanceAtAnUnresolvableHeadIsRefused(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.unbornHead()
	wantGitRefusal(t, "accept at an unborn HEAD", r.run(acceptIn("local", "fp-1")))
	if got := asList(r.ledger()["acceptances"]); len(got) != 0 {
		t.Errorf("an acceptance at an unborn HEAD was recorded: %v", got)
	}
}

// A ledger holding a recorded step is checked against the branch's history
// before anything reads it, so begin, accept and raise-cap are refused while
// git cannot resolve HEAD, and the ledger is left as it was rather than set aside.
func TestALedgerWithStepsIsNotReadAtAnUnresolvableHead(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.mustRecordPass([]any{}, []any{})
	before, err := os.ReadFile(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	r.unbornHead()
	wantGitRefusal(t, "begin at an unborn HEAD", r.begin(BeginOptions{}))
	wantGitRefusal(t, "accept at an unborn HEAD", r.run(acceptIn("local", "fp-1")))
	wantGitRefusal(t, "raise-cap at an unborn HEAD", r.raiseCap(Cap))
	if after, err := os.ReadFile(r.ledgerFile()); err != nil || !bytes.Equal(after, before) {
		t.Errorf("the ledger changed (%v):\n%s\nwant:\n%s", err, after, before)
	}
}

// A raise reports the phase's state, which reads git, so a raise whose HEAD
// git cannot resolve is refused and leaves the stored cap as it was.
func TestARaiseAtAnUnresolvableHeadKeepsTheStoredCap(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.unbornHead()
	wantGitRefusal(t, "raise-cap at an unborn HEAD", r.raiseCap(Cap))
	if got := r.ledger()["max"]; got != float64(DefaultMax) {
		t.Errorf("a refused raise changed the stored cap to %v, want %d", got, DefaultMax)
	}
}

// Noting a claimed acceptance names the HEAD it was claimed at, so a record
// whose HEAD git cannot resolve is refused and notes nothing.
func TestARefusedAcceptanceIsNotNotedAtAnUnresolvableHead(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.unbornHead()
	wantGitRefusal(t, "record at an unborn HEAD", r.record(r.unrecordedClaim()))
	ledger := r.ledger()
	if got := asList(ledger["refused_acceptances"]); len(got) != 0 {
		t.Errorf("a claim was noted at an unborn HEAD: %v", got)
	}
	if ledger["open"] == nil {
		t.Error("the refused record closed the step")
	}
}

// An acceptance that cannot be saved fails the command and leaves the ledger
// without it, so the owner is never told an acceptance holds that does not.
func TestAnAcceptanceThatCannotBeSavedFails(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.readOnlyLedgerDir()
	res, err := r.attempt(acceptIn("local", "fp-1"))
	if err == nil || res.stdout != "" {
		t.Fatalf("an unsaved acceptance exited %d, %v:\n%s", res.code, err, res.stdout)
	}
	if got := asList(r.ledger()["acceptances"]); len(got) != 0 {
		t.Errorf("an unsaved acceptance is in the ledger: %v", got)
	}
}

// A refused report whose claimed acceptance cannot be noted fails the command
// before it prints the refusal, so no account names a note the ledger lacks.
func TestARefusedAcceptanceThatCannotBeNotedFails(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.readOnlyLedgerDir()
	res, err := r.attempt(func(o Options) (int, error) { return Record(o, r.unrecordedClaim()) })
	if err == nil || res.stderr != "" {
		t.Fatalf("an unsaved note exited %d, %v:\n%s", res.code, err, res.stderr)
	}
	if got := asList(r.ledger()["refused_acceptances"]); len(got) != 0 {
		t.Errorf("an unsaved note is in the ledger: %v", got)
	}
}

// A lost ledger that cannot be set aside fails begin, which neither reads it
// nor writes a new ledger over it, with or without a --max.
func TestALostLedgerThatCannotBeSetAsideFailsBegin(t *testing.T) {
	for _, c := range []struct {
		name string
		b    BeginOptions
	}{
		{"no --max", BeginOptions{Max: DefaultMax}},
		{"the ceiling --max", BeginOptions{Max: Cap, MaxGiven: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.mustBegin("pass")
			if err := os.WriteFile(r.ledgerFile(), []byte("not json"), 0o600); err != nil {
				t.Fatal(err)
			}
			r.readOnlyLedgerDir()
			b := c.b
			b.Phase, b.Step = "local", "pass"
			res, err := r.attempt(func(o Options) (int, error) { return Begin(o, b) })
			if err == nil || res.stdout != "" {
				t.Fatalf("begin over a lost ledger it could not set aside exited %d, %v:\n%s", res.code, err, res.stdout)
			}
			if got, err := os.ReadFile(r.ledgerFile()); err != nil || string(got) != "not json" {
				t.Errorf("the lost ledger was not left in place: %q, %v", got, err)
			}
			if left, _ := filepath.Glob(r.ledgerFile() + ".lost-*"); len(left) != 0 {
				t.Errorf("the lost ledger was set aside: %v", left)
			}
		})
	}
}

// With no step open there is no step for an acceptance to miss, so every
// acceptance stands, one recorded in no step included. With a step open, one
// recorded in no step covers nothing.
func TestAnAcceptanceStandsWhileNoStepIsOpen(t *testing.T) {
	inPass := obj{"fingerprint": "fp-1", "step": "pass", "pass": int64(1)}
	inNoStep := obj{"fingerprint": "fp-1"}
	open := obj{"step": "pass", "pass": int64(1)}
	for _, c := range []struct {
		name    string
		a, open obj
		want    bool
	}{
		{"one of a pass, no step open", inPass, nil, true},
		{"one of no step, no step open", inNoStep, obj{}, true},
		{"one of the open pass", inPass, open, true},
		{"one of no step, a pass open", inNoStep, open, false},
		{"one of another pass", inPass, obj{"step": "pass", "pass": int64(2)}, false},
	} {
		if got := coversOpenStep(c.a, c.open); got != c.want {
			t.Errorf("%s: coversOpenStep = %v, want %v", c.name, got, c.want)
		}
	}
}

// gh that cannot be run for an issue's read fails the acceptance tracked by
// it as a form error naming why, the same as gh answering with no issue.
func TestAnIssueGhCannotRunForIsRefused(t *testing.T) {
	r := newRepo(t)
	// Answering the repository's name, gh empties its own script, so the
	// issue's read finds a program that cannot be executed.
	r.withGH(`: > "$0"; echo owner/repo; exit 0`, labelled("open"))
	r.mustBegin("pass")
	r.accept("fp-1")
	res := r.recordPass([]any{finding("fp-1", "RED")}, []any{acceptance("fp-1", "owner/repo#7")})
	want := refusedReport("fp-1: could not confirm issue owner/repo#7 exists: fork/exec " +
		filepath.Join(r.bin, "gh") + ": exec format error")
	wantFailure(t, "an issue gh cannot run for", res, want)
}

// A pass that landed fixes is read up to HEAD, so status is refused while git
// cannot resolve HEAD, even for a last step with no head_after to check the
// branch's history against.
func TestAPhaseWithFixesIsNotReadAtAnUnresolvableHead(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	fix := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", fix)})
	r.editLedger(func(ledger map[string]any) {
		steps := ledger["steps"].([]any)
		steps[len(steps)-1].(map[string]any)["head_after"] = ""
	})
	r.unbornHead()
	wantGitRefusal(t, "status at an unborn HEAD", r.run(func(o Options) (int, error) { return Status(o, "local") }))
}

// A capped phase lists the commits since its last pass began, so a last pass
// whose start git cannot find refuses status rather than listing none.
func TestACappedPhaseWhoseLastPassStartIsUnknownIsRefused(t *testing.T) {
	r := newRepo(t)
	if res := r.begin(BeginOptions{Max: 1}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	fix := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", fix)})
	unknown := strings.Repeat("0", 40)
	r.editLedger(func(ledger map[string]any) {
		steps := ledger["steps"].([]any)
		steps[len(steps)-1].(map[string]any)["head_before"] = unknown
	})
	res := r.run(func(o Options) (int, error) { return Status(o, "local") })
	if res.code != 1 || !strings.HasPrefix(res.stderr, "refused: git rev-list --reverse "+unknown+".."+fix+": ") || res.stdout != "" {
		t.Errorf("status of a capped phase whose last pass began at an unknown commit exited %d:\n%s%s", res.code, res.stdout, res.stderr)
	}
}

// path creates the ledger's directory, so a git directory holding a file
// where that directory goes fails path, which prints no ledger path.
func TestPathThatCannotCreateTheLedgerDirectoryFails(t *testing.T) {
	r := newRepo(t)
	if err := os.WriteFile(filepath.Join(r.dir, ".git", "agtk-review-ledger"), []byte("a file"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := r.attempt(func(o Options) (int, error) { return Path(o, "local") })
	if err == nil || res.code != 0 || res.stdout != "" {
		t.Errorf("path under a file exited %d, %v:\n%s", res.code, err, res.stdout)
	}
}
