//go:build unix

package reviewloop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// flock is the system call lockLedger takes the ledger's lock with.
var flock = syscall.Flock

// tryLock takes an exclusive flock on f without waiting, and reports false
// when another descriptor holds it.
func tryLock(f *os.File) (bool, error) {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) // #nosec G115 -- a file descriptor fits an int
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.EWOULDBLOCK):
			return false, nil
		default:
			return false, fmt.Errorf("lock %s: %w", f.Name(), err)
		}
	}
}

// lockLedger takes the exclusive lock on the ledger at path, a flock on
// path.lock beside it, blocking until no other command holds it, and returns
// the function that releases it. A command that writes the ledger holds the
// lock from its load to its last save, once per command: the ledger is
// rewritten whole, so a write landing between another writer's load and save
// is lost. A function that runs under the lock never takes it again, since a
// second flock of the file blocks on the first.
//
// Release closes the descriptor and leaves the lock file in place. Removing it
// would let one command lock a new file while another still holds the old
// one. The kernel releases the lock when the process exits, so a crash leaves
// no stale lock.
func lockLedger(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	name := path + ".lock"
	f, err := os.OpenFile(filepath.Clean(name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the ledger's lock %s: %w", name, err)
	}
	for {
		err = flock(int(f.Fd()), syscall.LOCK_EX) // #nosec G115 -- a file descriptor fits an int
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock the ledger's lock %s: %w", name, err)
	}
	return func() { _ = f.Close() }, nil
}
