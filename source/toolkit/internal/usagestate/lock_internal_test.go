//go:build unix

package usagestate

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// A caller that has waited is served before one that comes back for the lock.
// Without an order, the Collector's requests can keep the lock from one of
// their own until it gives up, and that request's usage rows are lost.
func TestAWaitingCallerGetsTheLockBeforeOneThatReturnsForIt(t *testing.T) {
	dir := t.TempDir()
	held, err := acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	var served atomic.Bool
	waited := make(chan error, 1)
	go func() {
		lk, err := acquire(dir)
		if err == nil {
			served.Store(true)
			err = lk.release()
		}
		waited <- err
	}()

	const returns = 20
	for range returns {
		time.Sleep(lockPoll / 2) // time for the waiter to be in line
		if err := held.release(); err != nil {
			t.Fatal(err)
		}
		if held, err = acquire(dir); err != nil {
			t.Fatal(err)
		}
		if served.Load() {
			break
		}
	}
	if !served.Load() {
		t.Errorf("the lock was retaken %d times ahead of a caller waiting for it", returns)
	}
	if err := held.release(); err != nil {
		t.Fatal(err)
	}
	if err := <-waited; err != nil {
		t.Errorf("the waiter was refused: %v", err)
	}
}

// The wait stays bounded for a caller in line, and giving up leaves the line
// usable for the next one.
func TestACallerGivesUpOnAHeldLockAndTheNextIsServed(t *testing.T) {
	dir := t.TempDir()
	held, err := acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := acquire(dir); !errors.Is(err, ErrBusy) {
		t.Errorf("err = %v, want ErrBusy", err)
	}
	if waited := time.Since(start); waited < lockWait || waited > 2*lockWait {
		t.Errorf("gave up after %s, want about %s", waited, lockWait)
	}
	if err := held.release(); err != nil {
		t.Fatal(err)
	}
	next, err := acquire(dir)
	if err != nil {
		t.Fatalf("the lock was not free after its release: %v", err)
	}
	if err := next.release(); err != nil {
		t.Fatal(err)
	}
}
