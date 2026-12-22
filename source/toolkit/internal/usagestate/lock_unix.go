//go:build unix

package usagestate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

// ErrBusy is returned when the lock is not free within the bounded wait. Test
// for it with errors.Is.
var ErrBusy = errors.New("usagestate: the usage lock is held by another caller")

// lock is a held flock on the usage lock file. The kernel releases it when the
// process dies, so a crash never leaves a stale lock behind.
type lock struct {
	f    *os.File
	turn <-chan struct{}
}

// acquire takes the exclusive lock in the Store's directory, creating it when
// absent, and returns ErrBusy when it cannot within lockWait.
//
// Callers of one Store first wait for its turn, a channel of one slot whose
// blocked senders the runtime serves in the order they came. A retried flock
// keeps no order: whoever asks as it is released has it, so without the turn a
// caller among busy ones can lose every attempt until its wait is over.
func (s *Store) acquire() (*lock, error) {
	deadline := time.Now().Add(lockWait)
	wait := time.NewTimer(lockWait)
	defer wait.Stop()
	select {
	case s.turn <- struct{}{}:
	case <-wait.C:
		return nil, ErrBusy
	}
	f, err := flockUntil(s.dir, deadline)
	if err != nil {
		<-s.turn
		return nil, err
	}
	return &lock{f: f, turn: s.turn}, nil
}

// flockUntil takes the exclusive flock in dir, creating dir when absent. It
// retries a non-blocking flock until deadline, then returns ErrBusy.
func flockUntil(dir string, deadline time.Time) (*os.File, error) {
	if err := EnsureDir(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, lockFileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, fileMode) // #nosec G304 -- agtk's own lock file in its state directory
	if err != nil {
		return nil, fmt.Errorf("usagestate: open %s: %w", path, err)
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) // #nosec G115 -- a file descriptor fits an int
		if err == nil {
			return f, nil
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

// release drops the lock and gives the turn to the next caller. Closing the
// descriptor releases the flock.
func (l *lock) release() error {
	err := l.f.Close()
	<-l.turn
	return err
}
