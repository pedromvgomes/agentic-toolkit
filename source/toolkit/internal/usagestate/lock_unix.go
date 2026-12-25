//go:build unix

package usagestate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const (
	lockFileName = "usage.lock"

	// lockWait bounds how long acquire retries before giving up. A caller must not
	// hang behind another flush.
	lockWait = 2 * time.Second

	// lockPoll is the pause between non-blocking attempts.
	lockPoll = 20 * time.Millisecond
)

// ErrBusy is returned when other callers, in this process or another, keep the
// lock for longer than the bounded wait. Test for it with errors.Is.
var ErrBusy = errors.New("usagestate: the usage lock is held by another caller")

// turns holds, for each state directory, a channel of one slot that this
// process's callers fill before trying the flock. Senders blocked on a channel
// are served in the order they came. flock has no order: callers that each
// polled it could be passed over by later ones until their wait ran out.
var turns sync.Map

// lock is a held flock on the usage lock file. The kernel releases it when the
// process dies, so a crash never leaves a stale lock behind.
type lock struct {
	f    *os.File
	turn chan struct{}
}

// acquire takes the exclusive lock in dir, creating dir when absent. It waits
// its turn among this process's callers, then retries a non-blocking flock,
// and returns ErrBusy once lockWait has passed in all.
func acquire(dir string) (_ *lock, err error) {
	if err := EnsureDir(dir); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(lockWait)
	slot, _ := turns.LoadOrStore(dir, make(chan struct{}, 1))
	turn := slot.(chan struct{})
	select {
	case turn <- struct{}{}:
	case <-time.After(lockWait):
		return nil, ErrBusy
	}
	defer func() {
		if err != nil {
			<-turn
		}
	}()
	path := filepath.Join(dir, lockFileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, fileMode) // #nosec G304 -- agtk's own lock file in its state directory
	if err != nil {
		return nil, fmt.Errorf("usagestate: open %s: %w", path, err)
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) // #nosec G115 -- a file descriptor fits an int
		if err == nil {
			return &lock{f: f, turn: turn}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, fmt.Errorf("usagestate: lock %s: %w", path, err)
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return nil, ErrBusy
		}
		time.Sleep(lockPoll)
	}
}

// release drops the lock and lets the next caller in line try for it. Closing
// the descriptor releases the flock.
func (l *lock) release() error {
	defer func() { <-l.turn }()
	return l.f.Close()
}
