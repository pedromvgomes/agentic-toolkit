//go:build !unix

package reviewloop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
)

const (
	// lockWait bounds how long lockLedger waits for another command to
	// release the ledger.
	lockWait = 30 * time.Second
	// lockPoll is the pause between attempts to create the lock file.
	lockPoll = 20 * time.Millisecond
)

// tryLock takes nothing on a platform without flock: every run holds the
// review lock, so concurrent runs are refused only by RecordReview, after both
// have reviewed.
func tryLock(*os.File) (bool, error) { return true, nil }

// lockLedger takes the exclusive lock on the ledger at path by creating
// path.lock beside it, which fails while another command holds it, and
// returns the function that releases it by removing the file. A command that
// writes the ledger holds the lock from its load to its last save, once per
// command: the ledger is rewritten whole, so a write landing between another
// writer's load and save is lost. A function that runs under the lock never
// takes it again, since the second attempt waits on the first.
//
// Only the holder removes the file, so no two commands hold it at once. A
// command that dies holding it leaves the file behind, and every writer is
// refused after lockWait until it is removed by hand.
func lockLedger(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	name := path + ".lock"
	deadline := time.Now().Add(lockWait)
	for {
		f, err := os.OpenFile(filepath.Clean(name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = f.Close()
			return func() { _ = os.Remove(name) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("create the ledger's lock %s: %w", name, err)
		}
		if time.Now().After(deadline) {
			return nil, ledgerdoc.Refuse("another command holds the ledger's lock %s; remove it if none is running", name)
		}
		time.Sleep(lockPoll)
	}
}
