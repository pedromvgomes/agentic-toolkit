package reviewloop

import (
	"os"
	"path/filepath"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
)

// ReviewLock is a phase's review held exclusively by this process. It is
// taken before OpenReview and released once RecordReview returns, so two runs
// on the same branch and phase cannot both open or continue a pass and spend
// a panel on it: the ledger holds nothing between the two that would refuse
// the second, and RecordReview refuses it only after its review has run. It is
// held by one repository on one machine, on either phase, so a run of the pr phase
// on another machine is refused only there.
type ReviewLock struct {
	f *os.File
}

// LockReview takes the phase's review lock: a flock on <phase>.review.lock
// beside the path of the phase's ledger, which the kernel releases when the
// process dies, so a run that crashes never leaves a stale lock behind. It is not
// the ledger's lock, <phase>.json.lock, which a write of the local ledger holds
// only from its load to its save: the review lock is held across a whole panel,
// and OpenReview and RecordReview each take the ledger's lock inside it. A lock
// another run holds is refused at once, writing `refused:` and its reason to
// stderr and returning 1; any other error is returned. On a platform without
// flock the lock is taken and excludes nothing.
func LockReview(o Options, phase string) (*ReviewLock, int, error) {
	lp := newLoop(o)
	l, err := lp.lockReview(phase)
	code, err := lp.finish(err)
	return l, code, err
}

func (lp *loop) lockReview(phase string) (*ReviewLock, error) {
	ledger, err := ledgerPath(lp.git, phase)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(ledger), 0o750); err != nil {
		return nil, err
	}
	path := filepath.Join(filepath.Dir(ledger), phase+".review.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) // #nosec G304 -- the lock beside the ledger at the path this package derives from the git common directory
	if err != nil {
		return nil, err
	}
	held, err := tryLock(f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !held {
		_ = f.Close()
		return nil, ledgerdoc.Refuse("a review of this pass is already running: wait for it to record its review")
	}
	return &ReviewLock{f: f}, nil
}

// Release drops the lock. Closing the descriptor releases the flock.
func (l *ReviewLock) Release() error {
	return l.f.Close()
}
