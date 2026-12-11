//go:build unix

package usagestate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

const deliverLockName = "deliver.lock"

// TryDeliver takes the delivery lock without waiting. The delivery lock is
// held by the one flusher that reads the pending batches, posts them and
// records the flush's outcome, so two flushers never post the same batches
// and a slow one cannot stamp its outcome over a later one's. It is separate
// from the state lock, which every operation of the Store takes on its own,
// so staging goes on while a flush delivers. A holder takes the delivery lock
// before any state lock and never the other way round.
//
// ok is false, with a nil error, when another process or another open of the
// lock in this process holds it. When ok is true, release drops the lock;
// the kernel also drops it when the process dies. A symlink at the lock's
// path is refused rather than followed.
func (s *Store) TryDeliver() (release func() error, ok bool, err error) {
	path := filepath.Join(s.dir, deliverLockName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, fileMode) // #nosec G304 -- agtk's own lock file in its state directory
	if err != nil {
		return nil, false, fmt.Errorf("usagestate: open %s: %w", path, err)
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) // #nosec G115 -- a file descriptor fits an int
		switch {
		case err == nil:
			return f.Close, true, nil
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.EWOULDBLOCK):
			_ = f.Close()
			return nil, false, nil
		default:
			_ = f.Close()
			return nil, false, fmt.Errorf("usagestate: lock %s: %w", path, err)
		}
	}
}
