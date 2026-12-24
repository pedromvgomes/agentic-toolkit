package reviewloop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// attempt runs f and returns what it printed alongside the error it returned.
func (r *repo) attempt(f func(Options) (int, error)) (result, error) {
	r.t.Helper()
	var stdout, stderr bytes.Buffer
	code, err := f(Options{Dir: r.dir, Stdout: &stdout, Stderr: &stderr})
	return result{code, stdout.String(), stderr.String()}, err
}

// unbornHead deletes the branch's ref, so HEAD still names the branch and
// the ledger is still found, while git cannot resolve HEAD to a commit.
func (r *repo) unbornHead() {
	r.t.Helper()
	r.git("update-ref", "-d", "refs/heads/feat")
}

// ledgerWriters are the commands of this package that write the ledger, each
// run against the local phase.
func ledgerWriters() map[string]func(Options) (int, error) {
	return map[string]func(Options) (int, error){
		"begin": func(o Options) (int, error) {
			return Begin(o, BeginOptions{Phase: "local", Step: "pass", Max: DefaultMax})
		},
		"raise": func(o Options) (int, error) { return Raise(o, RaiseOptions{Phase: "local", Max: DefaultMax + 1}) },
		"open review": func(o Options) (int, error) {
			_, code, err := OpenReview(o, "local", nil)
			return code, err
		},
		"record review": func(o Options) (int, error) {
			return RecordReview(o, "local", Pass{Number: 1}, Reviewed{})
		},
	}
}

// The ledger's lock is a file beside the ledger, under the git directory, so
// it never shows in the worktree.
func TestTheLedgersLockLivesBesideTheLedger(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	unlock, err := lockLedger(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(r.ledgerFile() + ".lock"); err != nil {
		t.Errorf("no lock beside the ledger while it is held: %v", err)
	}
	unlock()
	if status := r.git("status", "--porcelain", "--ignored"); status != "" {
		t.Errorf("the worktree holds files the commands wrote:\n%s", status)
	}
}

// A ledger whose lock cannot be opened is neither read nor written: each
// writer fails naming the lock, and no ledger appears.
func TestAWriterThatCannotOpenTheLockFails(t *testing.T) {
	for name, run := range ledgerWriters() {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			if err := os.MkdirAll(r.ledgerFile()+".lock", 0o750); err != nil {
				t.Fatal(err)
			}
			res, err := r.attempt(run)
			if err == nil || !strings.Contains(err.Error(), "the ledger's lock ") ||
				!strings.Contains(err.Error(), filepath.Join("agtk-review-ledger", "feat", "local.json.lock")) {
				t.Fatalf("%s with a directory at the lock returned %v (exit %d):\n%s", name, err, res.code, res.stderr)
			}
			if _, err := os.Stat(r.ledgerFile()); !os.IsNotExist(err) {
				t.Errorf("%s wrote a ledger it held no lock on: %v", name, err)
			}
		})
	}
}

// Every writer waits while another command holds the ledger's lock, and
// goes on once it is released.
func TestEveryWriterWaitsForTheLedgersLock(t *testing.T) {
	for name, run := range ledgerWriters() {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			unlock, err := lockLedger(r.ledgerFile())
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = run(Options{Dir: r.dir})
			}()
			select {
			case <-done:
				unlock()
				t.Fatalf("%s ran while another command held the ledger's lock", name)
			case <-time.After(200 * time.Millisecond):
			}
			unlock()
			select {
			case <-done:
			case <-time.After(30 * time.Second):
				t.Fatalf("%s did not go on once the ledger's lock was released", name)
			}
		})
	}
}

// A raise made while `loop run` records its review lands in the same ledger
// as the review: each holds the ledger's lock from its read to its save, so
// neither rewrites the ledger over the other's write.
func TestARaiseRacingARecordedReviewLosesNeither(t *testing.T) {
	r := newRepo(t)
	for i := range 20 {
		phase := fmt.Sprintf("race-%d", i)
		p, code, err := OpenReview(Options{Dir: r.dir}, phase, nil)
		if err != nil || code != 0 {
			t.Fatalf("open review %s exited %d: %v", phase, code, err)
		}
		var wg sync.WaitGroup
		codes := make([]int, 2)
		errs := make([]error, 2)
		stderr := make([]bytes.Buffer, 2)
		wg.Go(func() {
			codes[0], errs[0] = RecordReview(Options{Dir: r.dir, Stderr: &stderr[0]}, phase, p,
				Reviewed{Head: p.Head, Available: true, CostUSD: 0.5})
		})
		wg.Go(func() {
			codes[1], errs[1] = Raise(Options{Dir: r.dir, Stderr: &stderr[1]}, RaiseOptions{Phase: phase, Max: DefaultMax + 1})
		})
		wg.Wait()
		for n, what := range []string{"record review", "raise"} {
			if errs[n] != nil || codes[n] != 0 {
				t.Fatalf("%s %s exited %d (%v):\n%s", what, phase, codes[n], errs[n], stderr[n].String())
			}
		}
		ledger := r.ledgerOf(phase)
		if ledger["max"] != float64(DefaultMax+1) {
			t.Errorf("%s: the raise was lost: max is %v", phase, ledger["max"])
		}
		if raised, _ := ledger["raised"].([]any); len(raised) != 1 {
			t.Errorf("%s: the ledger records %d raises, want 1", phase, len(raised))
		}
		open, _ := ledger["open"].(map[string]any)
		if reviewed, ok := open["reviewed"].(map[string]any); !ok || reviewed["available"] != true {
			t.Errorf("%s: the recorded review was lost: %v", phase, open)
		}
	}
}

// ledgerOf is the stored ledger of phase.
func (r *repo) ledgerOf(phase string) map[string]any {
	r.t.Helper()
	data, err := os.ReadFile(filepath.Join(filepath.Dir(r.ledgerFile()), phase+".json"))
	if err != nil {
		r.t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		r.t.Fatal(err)
	}
	return out
}

// A ledger read without its lock is never written.
func TestALedgerReadWithoutItsLockIsNotSaved(t *testing.T) {
	r := newRepo(t)
	unlocked := &Ledger{home: &fileHome{path: r.ledgerFile()}, doc: obj{"version": Version}}
	if err := unlocked.Save(); !errors.Is(err, errUnlocked) {
		t.Errorf("a save without the lock returned %v, want %v", err, errUnlocked)
	}
	if _, err := os.Stat(r.ledgerFile()); !os.IsNotExist(err) {
		t.Errorf("a save without the lock wrote the ledger: %v", err)
	}
	ledger := r.mustLoad()
	ledger.Release()
	ledger.Release()
	if err := ledger.Save(); !errors.Is(err, errUnlocked) {
		t.Errorf("a save after Release returned %v, want %v", err, errUnlocked)
	}
	var none *Ledger
	none.Release()
}

// mustLoad begins a pass and returns the phase's ledger, holding its lock.
func (r *repo) mustLoad() *Ledger {
	r.t.Helper()
	r.mustBegin("pass")
	ledger, lost, err := Load(r.dir, "local")
	if err != nil || ledger == nil {
		r.t.Fatalf("the ledger did not load: %v %q", err, lost)
	}
	return ledger
}

// A ledger holding a recorded step is checked against the branch's history
// before anything reads it, so begin and raise are refused while git cannot
// resolve HEAD, and the ledger is left as it was rather than set aside.
func TestALedgerWithStepsIsNotReadAtAnUnresolvableHead(t *testing.T) {
	r := newRepo(t)
	r.openReview(func(string) error { return nil })
	r.recordPass(nil, "")
	before, err := os.ReadFile(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	r.unbornHead()
	wantGitRefusal(t, "begin at an unborn HEAD", r.begin(BeginOptions{}))
	wantGitRefusal(t, "raise at an unborn HEAD", r.raise(Cap))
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
	wantGitRefusal(t, "raise at an unborn HEAD", r.raise(Cap))
	ledger := r.ledger()
	if got := ledger["max"]; got != float64(DefaultMax) {
		t.Errorf("a refused raise changed the stored cap to %v, want %d", got, DefaultMax)
	}
	if _, ok := ledger["raised"]; ok {
		t.Errorf("a refused raise was recorded: %v", ledger["raised"])
	}
}

// wantGitRefusal fails unless res is the refusal of a git call that could
// not resolve HEAD.
func wantGitRefusal(t *testing.T, what string, res result) {
	t.Helper()
	if res.code != 1 || !strings.HasPrefix(res.stderr, "refused: git rev-parse HEAD: fatal: ") || res.stdout != "" {
		t.Errorf("%s exited %d:\n%s%s", what, res.code, res.stdout, res.stderr)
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

// The ledger is keyed by branch, so a raise on a detached HEAD is refused,
// and a raise that cannot save the ledger is an error, not a raise.
func TestRaiseReportsWhatStopsIt(t *testing.T) {
	r := newRepo(t)
	r.git("checkout", "--quiet", "--detach")
	wantFailure(t, "a raise on a detached HEAD", r.raise(Cap), "refused: HEAD is detached: the ledger is keyed by branch\n")

	r = newRepo(t)
	r.mustBegin("pass")
	if os.Geteuid() == 0 {
		t.Skip("root writes into a directory whatever its mode")
	}
	dir := filepath.Dir(r.ledgerFile())
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o750) })
	res, err := r.attempt(func(o Options) (int, error) { return Raise(o, RaiseOptions{Phase: "local", Max: Cap}) })
	if err == nil || res.stdout != "" {
		t.Errorf("a raise that cannot save exited %d, %v:\n%s", res.code, err, res.stdout)
	}
	if err := os.Chmod(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if got := r.ledger()["max"]; got != float64(DefaultMax) {
		t.Errorf("a raise that could not save left a cap of %v, want %d", got, DefaultMax)
	}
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

// A raise started while another command holds the ledger from its read waits
// for that command's save, then reads the ledger with the change in it, so the
// saved ledger holds both the change and the raised cap.
func TestARaiseWaitsForTheHolderOfTheLedgerAndKeepsItsChange(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	ledger := r.mustLoad()
	raised := make(chan error, 1)
	go func() {
		code, err := Raise(Options{Dir: r.dir}, RaiseOptions{Phase: "local", Max: DefaultMax + 1})
		if err == nil && code != 0 {
			err = fmt.Errorf("the raise exited %d", code)
		}
		raised <- err
	}()
	select {
	case err := <-raised:
		ledger.Release()
		t.Fatalf("the raise ran while another command held the ledger: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	ledger.doc["held"] = "change"
	if err := ledger.Save(); err != nil {
		t.Fatal(err)
	}
	ledger.Release()
	select {
	case err := <-raised:
		if err != nil {
			t.Fatalf("the raise failed once the ledger was released: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the raise did not go on once the ledger was released")
	}
	stored := r.ledgerOf("local")
	if stored["held"] != "change" {
		t.Errorf("the holder's change was overwritten by the raise: %v", stored["held"])
	}
	if stored["max"] != float64(DefaultMax+1) {
		t.Errorf("the raise was lost: max is %v", stored["max"])
	}
}
