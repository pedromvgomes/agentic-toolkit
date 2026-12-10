//go:build unix

package reviewloop

import (
	"os"
	"path/filepath"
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
	if _, err := os.Stat(filepath.Join(filepath.Dir(r.ledgerFile()), "local.lock")); err != nil {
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
