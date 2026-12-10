//go:build unix

package reviewloop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func (r *repo) lockReview() (*ReviewLock, result) {
	r.t.Helper()
	var l *ReviewLock
	res := r.run(func(o Options) (int, error) {
		var code int
		var err error
		l, code, err = LockReview(o, "local")
		return code, err
	})
	return l, res
}

// A phase's review is held by one run at a time: a second run is refused
// while the first holds it, and takes it once the first releases it.
func TestLockReviewRefusesASecondRunWhileTheFirstHoldsIt(t *testing.T) {
	r := newRepo(t)
	first, res := r.lockReview()
	if res.code != 0 || res.stderr != "" {
		t.Fatalf("the first run did not take the lock (exit %d):\n%s", res.code, res.stderr)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(r.ledgerFile()), "local.review.lock")); err != nil {
		t.Errorf("the lock is not beside the ledger: %v", err)
	}

	_, res = r.lockReview()
	wantFailure(t, "a second run", res, "refused: a review of this pass is already running: wait for it to record its review\n")
	if _, err := os.Stat(r.ledgerFile()); !os.IsNotExist(err) {
		t.Errorf("taking the lock wrote the ledger: %v", err)
	}

	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	again, res := r.lockReview()
	if res.code != 0 || res.stderr != "" {
		t.Fatalf("the lock was not taken once released (exit %d):\n%s", res.code, res.stderr)
	}
	if err := again.Release(); err != nil {
		t.Fatal(err)
	}
}

// Each phase has its own lock: a review of the pr phase runs while one of the
// local phase does.
func TestLockReviewHoldsEachPhaseApart(t *testing.T) {
	r := newRepo(t)
	local, res := r.lockReview()
	if res.code != 0 {
		t.Fatalf("the local phase's lock was not taken:\n%s", res.stderr)
	}
	defer func() { _ = local.Release() }()
	res = r.run(func(o Options) (int, error) {
		l, code, err := LockReview(o, "pr")
		if l != nil {
			defer func() { _ = l.Release() }()
		}
		return code, err
	})
	if res.code != 0 || res.stderr != "" {
		t.Errorf("the pr phase's lock was refused while the local phase's was held (exit %d):\n%s", res.code, res.stderr)
	}
}

// useFlock makes lockLedger take its lock through f for the rest of the test.
func useFlock(t *testing.T, f func(fd, how int) error) {
	t.Helper()
	saved := flock
	flock = f
	t.Cleanup(func() { flock = saved })
}

// A ledger lock interrupted by a signal is taken again, so an interruption
// never refuses a command that would have got the lock.
func TestAnInterruptedLockIsTakenAgain(t *testing.T) {
	calls := 0
	useFlock(t, func(fd, how int) error {
		calls++
		if calls == 1 {
			return syscall.EINTR
		}
		return syscall.Flock(fd, how)
	})
	unlock, err := lockLedger(filepath.Join(t.TempDir(), "local.json"))
	if err != nil {
		t.Fatalf("an interrupted lock was not taken again: %v", err)
	}
	unlock()
	if calls != 2 {
		t.Errorf("flock was called %d times, want 2", calls)
	}
}

// A ledger lock the system refuses fails the command, naming the lock file,
// and hands back nothing to release.
func TestALockTheSystemRefusesFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "local.json")
	calls := 0
	useFlock(t, func(int, int) error { calls++; return syscall.ENOLCK })
	unlock, err := lockLedger(path)
	if !errors.Is(err, syscall.ENOLCK) || !strings.Contains(err.Error(), "lock the ledger's lock "+path+".lock") {
		t.Fatalf("a refused flock returned %v", err)
	}
	if unlock != nil {
		t.Error("a refused flock returned a release function")
	}
	if calls != 1 {
		t.Errorf("a refused flock was tried %d times, want 1", calls)
	}
}

// A ledger whose directory cannot be made has no lock, and the lock file is
// not created anywhere else.
func TestALockWhoseDirectoryCannotBeMadeFails(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "feat"), []byte("a file, not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockLedger(filepath.Join(dir, "feat", "local.json"))
	if err == nil {
		unlock()
		t.Fatal("a lock under a file was taken")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.lock")); len(left) != 0 {
		t.Errorf("a lock file was created elsewhere: %v", left)
	}
}

// The review lock and the ledger's lock are two files: a run holding the
// phase's review lock across its panel leaves the ledger free for a write
// that comes while the panel runs.
func TestTheReviewLockLeavesTheLedgerFree(t *testing.T) {
	r := newRepo(t)
	review, res := r.lockReview()
	if res.code != 0 {
		t.Fatalf("the review lock was not taken:\n%s", res.stderr)
	}
	defer func() { _ = review.Release() }()
	unlock, err := lockLedger(r.ledgerFile())
	if err != nil {
		t.Fatalf("the ledger's lock was not taken while the review lock was held: %v", err)
	}
	unlock()
	reviewLock := filepath.Join(filepath.Dir(r.ledgerFile()), "local.review.lock")
	if reviewLock == r.ledgerFile()+".lock" {
		t.Fatalf("the review lock and the ledger's lock are the same file: %s", reviewLock)
	}
	for _, f := range []string{reviewLock, r.ledgerFile() + ".lock"} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("no lock file %s: %v", f, err)
		}
	}
}

// A lock that cannot be taken at all, as opposed to one another holds, is an
// error and not a held-by-someone-else answer.
func TestTryLockOfAClosedFileFails(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "lock")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	held, err := tryLock(f)
	if held || err == nil || !strings.Contains(err.Error(), "lock "+f.Name()) {
		t.Errorf("tryLock = %v, %v; want an error naming the file", held, err)
	}
}
