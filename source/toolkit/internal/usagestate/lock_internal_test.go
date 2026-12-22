//go:build unix

package usagestate

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// Callers of one Store take the lock in the order they asked, so one that asks
// again the moment it lets go does not keep another waiting until ErrBusy.
func TestACallerThatKeepsTakingTheLockLetsAnotherIn(t *testing.T) {
	s, err := Open(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var turns atomic.Int64
	stop, held, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			lk, err := s.acquire()
			if err != nil {
				done <- err
				return
			}
			if turns.Add(1) == 1 {
				close(held)
			}
			time.Sleep(5 * time.Millisecond)
			if err := lk.release(); err != nil {
				done <- err
				return
			}
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
		}
	}()
	<-held
	for range 10 {
		before := turns.Load()
		lk, err := s.acquire()
		if err != nil {
			t.Errorf("the second caller never got the lock: %v", err)
			break
		}
		if waited := turns.Load() - before; waited > 3 {
			t.Errorf("the second caller waited out %d turns of the first", waited)
		}
		if err := lk.release(); err != nil {
			t.Error(err)
		}
	}
	close(stop)
	if err := <-done; err != nil {
		t.Error(err)
	}
}

// A caller waits no longer behind another caller of the same Store than behind
// another process, and one that gave up leaves nothing held.
func TestAcquireGivesUpBehindACallerOfTheSameStore(t *testing.T) {
	s, err := Open(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	held, err := s.acquire()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := s.WithDestination("elsewhere").acquire(); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second acquire = %v, want ErrBusy", err)
	}
	if waited := time.Since(start); waited < lockWait || waited > 4*lockWait {
		t.Errorf("a second acquire gave up after %v, want about %v", waited, lockWait)
	}
	if err := held.release(); err != nil {
		t.Fatal(err)
	}
	again, err := s.acquire()
	if err != nil {
		t.Fatalf("acquire once the lock is free = %v", err)
	}
	if err := again.release(); err != nil {
		t.Error(err)
	}
}
