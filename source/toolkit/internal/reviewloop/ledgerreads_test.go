package reviewloop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
)

// wantNoLedgerAndNothingLost fails unless Load returned no ledger, an empty
// lost reason and an error containing want: a Load that fails reports no
// reason the ledger was set aside, since none was.
func wantNoLedgerAndNothingLost(t *testing.T, what string, ledger *Ledger, lost string, err error, want string) {
	t.Helper()
	if ledger != nil {
		ledger.Release()
		t.Errorf("%s returned a ledger", what)
	}
	if lost != "" {
		t.Errorf("%s reported lost %q, want none", what, lost)
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s error = %v, want one containing %q", what, err, want)
	}
}

func TestLoadOnADetachedHeadFailsWithNothingLost(t *testing.T) {
	r := newRepo(t)
	r.git("checkout", "--quiet", "--detach")
	ledger, lost, err := Load(r.dir, "local")
	wantNoLedgerAndNothingLost(t, "Load on a detached HEAD", ledger, lost, err, "HEAD is detached")
}

func TestLoadWhoseLockCannotBeOpenedFailsWithNothingLost(t *testing.T) {
	r := newRepo(t)
	if err := os.MkdirAll(r.ledgerFile()+".lock", 0o750); err != nil {
		t.Fatal(err)
	}
	ledger, lost, err := Load(r.dir, "local")
	wantNoLedgerAndNothingLost(t, "Load with a directory at the lock", ledger, lost, err, "the ledger's lock ")
}

func TestLoadAtAnUnresolvableHeadFailsWithNothingLostAndReleasesTheLock(t *testing.T) {
	r := newRepo(t)
	r.openReview(func(string, string) error { return nil })
	r.recordPass(nil, "")
	r.unbornHead()
	ledger, lost, err := Load(r.dir, "local")
	wantNoLedgerAndNothingLost(t, "Load at an unborn HEAD", ledger, lost, err, "git rev-parse HEAD")
	// A lock the failed Load kept would make this second Load wait forever.
	ledger, lost, err = Load(r.dir, "local")
	wantNoLedgerAndNothingLost(t, "a second Load at an unborn HEAD", ledger, lost, err, "git rev-parse HEAD")
}

func TestLoadOfALedgerWhoseLastHeadIsNotInHistoryNamesItLost(t *testing.T) {
	r := newRepo(t)
	r.openReview(func(string, string) error { return nil })
	r.recordPass(nil, "")
	recorded := r.head()
	r.commit("a.go", 1)
	l, lost, err := Load(r.dir, "local")
	if err != nil || l == nil || lost != "" {
		t.Fatalf("Load with the recorded head in history = %v, %q, %v; want a ledger", l, lost, err)
	}
	l.Release()

	r.git("checkout", "--quiet", "-b", "other", recorded)
	other := r.commit("b.go", 2)
	r.git("checkout", "--quiet", "feat")
	ledger := r.ledger()
	steps := ledger["steps"].([]any)
	steps[len(steps)-1].(map[string]any)["head_after"] = other
	if err := save(r.ledgerFile(), ledger); err != nil {
		t.Fatal(err)
	}
	l, lost, err = Load(r.dir, "local")
	if err != nil || l != nil {
		t.Fatalf("Load = %v, %q, %v; want no ledger and no error", l, lost, err)
	}
	if want := "its last recorded head " + other[:12] + " is not in this branch's history"; lost != want {
		t.Errorf("lost = %q, want %q", lost, want)
	}
}

// continuable decides whether an open step's review may go on, and answers
// false with a refusal for each way it may not.
func TestContinuableRefusesAnOpenStepAReviewCannotRunIn(t *testing.T) {
	r := newRepo(t)
	start := r.head()
	moved := r.commit("a.go", 1)
	lp := newLoop(Options{Dir: r.dir})
	other := r.git("commit-tree", "-m", "orphan", "HEAD^{tree}")

	for _, c := range []struct {
		name string
		open obj
		head string
		want string
	}{
		{"a step that is not a pass", obj{"step": "check", "head": start}, start,
			"a check step is open: record it with `agtk code-review triage record` before a pass reviews"},
		{"a pass that holds its review", obj{"step": "pass", "head": start, "reviewed": obj{}}, start,
			"this pass already holds its review; triage it and record it with `agtk code-review triage record`"},
		{"a pass that holds a rejected report", obj{"step": "pass", "head": start, "reviewed": obj{}, "violations": []any{}}, start,
			"this pass holds a rejected report; correct it and record it again with `agtk code-review triage record`"},
		{"a pass opened by begin that HEAD moved past", obj{"step": "pass", "head": start}, moved,
			"the open pass began at " + start[:12] + ", was opened by `begin`, and HEAD has moved since: " +
				"its start is kept so the commits since count as its fixes. Continue it with " +
				"`agtk code-review loop begin --phase local --step pass --resume` and record it with " +
				"`agtk code-review triage record --phase local`"},
		{"a pass whose start is not in HEAD's history", obj{"step": "pass", "head": other, openedByKey: openedByRun}, moved,
			"the open pass began at " + other[:12] + " and HEAD has moved since: its review would read commits " +
				"the pass then counts as its fixes"},
	} {
		t.Run(c.name, func(t *testing.T) {
			continued, err := lp.continuable("local", c.open, c.head)
			if continued {
				t.Errorf("the pass was continued")
			}
			var refusal *ledgerdoc.Refusal
			if !errors.As(err, &refusal) || err.Error() != c.want {
				t.Errorf("err = %v, want the refusal %q", err, c.want)
			}
		})
	}

	t.Run("a pass still at its start", func(t *testing.T) {
		continued, err := lp.continuable("local", obj{"step": "pass", "head": moved}, moved)
		if continued || err != nil {
			t.Errorf("continuable = %v, %v; want false and no error", continued, err)
		}
	})
	t.Run("a pass opened by loop run that HEAD moved past", func(t *testing.T) {
		continued, err := lp.continuable("local", obj{"step": "pass", "head": start, openedByKey: openedByRun}, moved)
		if !continued || err != nil {
			t.Errorf("continuable = %v, %v; want true and no error", continued, err)
		}
	})
}

// A phase that is stalled, left for a person, or rejected is refused a
// review, naming which.
func TestOpenReviewRefusesAPhaseThatIsStalledLeftOrRejected(t *testing.T) {
	for _, c := range []struct {
		name   string
		mutate func(l obj, head string)
		want   string
	}{
		{"stalled", func(l obj, head string) {
			l["steps"].([]any)[0].(obj)["unfixed"] = []any{"fp-1"}
		}, "refused: the phase is stalled: its last step left findings unfixed\n"},
		{"left", func(l obj, head string) {
			l["entries"].([]any)[0].(obj)["outcome"] = "left"
		}, "refused: the phase is left: nothing is left to review but findings left for a person\n"},
		{"rejected", func(l obj, head string) {
			v := obj{"at": "t", "head": head, "errors": []any{"wrong"}}
			l["open"] = obj{"step": "pass", "pass": 2, "head": head, "violations": []any{v, v, v}}
		}, "refused: the phase is rejected: 3 reports of this pass were rejected. The owner decides what happens to the step: ask them\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			l := validLedger()
			l["open"] = nil
			l["steps"].([]any)[0].(obj)["head_after"] = r.head()
			c.mutate(l, r.head())
			if err := save(r.ledgerFile(), l); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(r.ledgerFile())
			if err != nil {
				t.Fatal(err)
			}
			_, res := r.openReview(nil)
			wantFailure(t, "a review of a "+c.name+" phase", res, c.want)
			if after, _ := os.ReadFile(r.ledgerFile()); string(after) != string(before) {
				t.Errorf("a refused review changed the ledger:\n%s", after)
			}
		})
	}
}

// The lock on a phase's review is refused where it cannot be made: on a
// detached HEAD, under a ledger directory that is a file, and over a lock that
// is a directory. Nothing is left locked.
func TestLockReviewThatCannotBeMadeFailsAndLocksNothing(t *testing.T) {
	lock := func(r *repo) (*ReviewLock, result, error) {
		var l *ReviewLock
		res, err := r.attempt(func(o Options) (int, error) {
			var code int
			var err error
			l, code, err = LockReview(o, "local")
			return code, err
		})
		return l, res, err
	}
	t.Run("detached HEAD", func(t *testing.T) {
		r := newRepo(t)
		r.git("checkout", "--quiet", "--detach")
		l, res, err := lock(r)
		if l != nil || err != nil {
			t.Fatalf("LockReview = %v, %v; want a refusal", l, err)
		}
		wantFailure(t, "a lock on a detached HEAD", res, "refused: HEAD is detached: the ledger is keyed by branch\n")
	})
	t.Run("ledger directory is a file", func(t *testing.T) {
		r := newRepo(t)
		if err := os.WriteFile(filepath.Join(r.dir, ".git", "agtk-review-ledger"), []byte("a file"), 0o600); err != nil {
			t.Fatal(err)
		}
		if l, _, err := lock(r); l != nil || err == nil {
			t.Errorf("LockReview = %v, %v; want an error", l, err)
		}
	})
	t.Run("lock is a directory", func(t *testing.T) {
		r := newRepo(t)
		if err := os.MkdirAll(filepath.Join(filepath.Dir(r.ledgerFile()), "local.review.lock"), 0o750); err != nil {
			t.Fatal(err)
		}
		if l, _, err := lock(r); l != nil || err == nil {
			t.Errorf("LockReview = %v, %v; want an error", l, err)
		}
	})
}

// A ledger is not saved into a directory that cannot be made, and a value
// that cannot be written as JSON is not saved at all.
func TestSaveFailsWhereTheLedgerCannotBeWritten(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := save(filepath.Join(file, "sub", "local.json"), validLedger()); err == nil {
		t.Error("a ledger saved under a file")
	}
	target := filepath.Join(dir, "local.json")
	if err := save(target, obj{"unwritable": make(chan int)}); err == nil {
		t.Error("a value JSON cannot hold was saved")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("a failed save left a ledger: %v", err)
	}
}

func TestSettingAsideALedgerThatIsAbsentDoesNothing(t *testing.T) {
	dir := t.TempDir()
	if err := setAside(filepath.Join(dir, "absent.json")); err != nil {
		t.Errorf("setAside of an absent ledger = %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Errorf("setAside of an absent ledger left %v (%v)", entries, err)
	}
}
