//go:build unix

package tests

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// holdLock takes an exclusive flock on path through a descriptor of its own,
// which conflicts with the Store's even within one process, and releases it
// when the test ends.
func holdLock(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("open lock: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatalf("flock: %v", err)
	}
}

func mustFlushState(t *testing.T, s *usagestate.Store) usagestate.FlushState {
	t.Helper()
	st, err := s.FlushState()
	if err != nil {
		t.Fatalf("FlushState: %v", err)
	}
	return st
}

func TestFlushStateIsZeroBeforeAnyFlush(t *testing.T) {
	s, _ := newStore(t)
	if st := mustFlushState(t, s); !reflect.DeepEqual(st, usagestate.FlushState{}) {
		t.Errorf("FlushState = %+v, want zero", st)
	}
}

func TestFlushAndFailureStampsAreKeptApart(t *testing.T) {
	s, stateDir := newStore(t)
	flushed := time.Date(2026, 12, 6, 10, 0, 0, 123, time.UTC)
	failed := flushed.Add(time.Minute)

	if err := s.RecordFlush(flushed); err != nil {
		t.Fatalf("RecordFlush: %v", err)
	}
	if err := s.RecordFailure(failed, "HTTP 503"); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	st := mustFlushState(t, s)
	if !st.LastFlush.Equal(flushed) || !st.LastFailure.Equal(failed) || st.FailureReason != "HTTP 503" {
		t.Errorf("FlushState = %+v, want the flush at %v and the failure at %v", st, flushed, failed)
	}

	later := failed.Add(time.Minute)
	if err := s.RecordFlush(later); err != nil {
		t.Fatalf("RecordFlush: %v", err)
	}
	st = mustFlushState(t, s)
	if !st.LastFlush.Equal(later) || !st.LastFailure.Equal(failed) {
		t.Errorf("FlushState = %+v, want the later flush beside the kept failure", st)
	}
	assertNoLeftovers(t, stateDir)
}

func TestRecordFlushIfDrainedStampsAnEmptyOutbox(t *testing.T) {
	s, stateDir := newStore(t)
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

	drained, err := s.RecordFlushIfDrained(at)
	if err != nil {
		t.Fatalf("RecordFlushIfDrained: %v", err)
	}
	if !drained {
		t.Error("RecordFlushIfDrained = false on an empty Outbox, want true")
	}
	if st := mustFlushState(t, s); !st.LastFlush.Equal(at) {
		t.Errorf("LastFlush = %v, want %v", st.LastFlush, at)
	}
	assertNoLeftovers(t, stateDir)
}

func TestRecordFlushIfDrainedStampsNothingWhileABatchIsPending(t *testing.T) {
	s, _ := newStore(t)
	earlier := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	if err := s.RecordFlush(earlier); err != nil {
		t.Fatalf("RecordFlush: %v", err)
	}
	if err := s.RecordFailure(earlier.Add(time.Minute), "HTTP 503"); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	mustStage(t, s, rows("req_1"))

	drained, err := s.RecordFlushIfDrained(earlier.Add(time.Hour))
	if err != nil {
		t.Fatalf("RecordFlushIfDrained: %v", err)
	}
	if drained {
		t.Error("RecordFlushIfDrained = true with a batch pending, want false")
	}
	st := mustFlushState(t, s)
	if !st.LastFlush.Equal(earlier) || st.FailureReason != "HTTP 503" {
		t.Errorf("FlushState = %+v, want the earlier stamps kept", st)
	}
	if n := len(mustPending(t, s)); n != 1 {
		t.Errorf("%d batches pending, want the staged batch kept", n)
	}
}

func TestRecordFlushIfDrainedCountsOnlyTheStoresDestination(t *testing.T) {
	s, _ := newStore(t)
	mine := s.WithDestination("sha256:aa")
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	mustStage(t, s.WithDestination("sha256:bb"), rows("req_1"))

	if drained, err := mine.RecordFlushIfDrained(at); err != nil || !drained {
		t.Fatalf("RecordFlushIfDrained with only another destination's batch = %v, %v; want true", drained, err)
	}
	mustStage(t, mine, rows("req_2"))
	if drained, err := mine.RecordFlushIfDrained(at.Add(time.Hour)); err != nil || drained {
		t.Fatalf("RecordFlushIfDrained with its own batch pending = %v, %v; want false", drained, err)
	}
	if st := mustFlushState(t, s); !st.LastFlush.Equal(at) {
		t.Errorf("LastFlush = %v, want %v", st.LastFlush, at)
	}
}

func TestAStampOfAnotherDestinationIsResetOnWrite(t *testing.T) {
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	s, _ := newStore(t)
	a, b := s.WithDestination("sha256:aa"), s.WithDestination("sha256:bb")
	want := func(want usagestate.FlushState) {
		t.Helper()
		if st := mustFlushState(t, s); st != want {
			t.Errorf("FlushState = %+v, want %+v", st, want)
		}
	}

	if err := a.RecordFailure(at, "HTTP 401"); err != nil {
		t.Fatal(err)
	}
	want(usagestate.FlushState{Destination: "sha256:aa", LastFailure: at, FailureReason: "HTTP 401"})

	mustStage(t, b, rows("req_1"))
	if drained, err := b.RecordFlushIfDrained(at); err != nil || drained {
		t.Fatalf("RecordFlushIfDrained with a batch pending = %v, %v; want false", drained, err)
	}
	want(usagestate.FlushState{Destination: "sha256:aa", LastFailure: at, FailureReason: "HTTP 401"})

	if err := b.RecordFlush(at); err != nil {
		t.Fatal(err)
	}
	want(usagestate.FlushState{Destination: "sha256:bb", LastFlush: at})

	if err := a.RecordFailure(at, "HTTP 503"); err != nil {
		t.Fatal(err)
	}
	want(usagestate.FlushState{Destination: "sha256:aa", LastFailure: at, FailureReason: "HTTP 503"})
}

func TestStampsWithoutADestinationAreResetByABoundStore(t *testing.T) {
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	s, stateDir := newStore(t)
	writeFile(t, filepath.Join(stateDir, "flush.json"),
		`{"version": 1, "last_failure": "2026-12-06T09:00:00Z", "failure_reason": "HTTP 401"}`)
	if st := mustFlushState(t, s); st.Destination != "" || st.FailureReason != "HTTP 401" {
		t.Fatalf("FlushState = %+v, want the failure with no destination", st)
	}
	if err := s.WithDestination("sha256:aa").RecordFlush(at); err != nil {
		t.Fatal(err)
	}
	if st, want := mustFlushState(t, s), (usagestate.FlushState{Destination: "sha256:aa", LastFlush: at}); st != want {
		t.Errorf("FlushState = %+v, want %+v", st, want)
	}
	assertNoLeftovers(t, stateDir)
}

func TestRecordFlushIfDrainedReturnsErrBusyWhileAnotherHolderKeepsTheLock(t *testing.T) {
	s, stateDir := newStore(t)
	holdLock(t, filepath.Join(stateDir, "usage.lock"))
	if _, err := s.RecordFlushIfDrained(time.Now()); !errors.Is(err, usagestate.ErrBusy) {
		t.Fatalf("RecordFlushIfDrained under a held lock: err = %v, want ErrBusy", err)
	}
}

func TestFlushStateIsReadableWhileAnotherHolderKeepsTheLock(t *testing.T) {
	s, stateDir := newStore(t)
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	if err := s.RecordFlush(at); err != nil {
		t.Fatalf("RecordFlush: %v", err)
	}
	holdLock(t, filepath.Join(stateDir, "usage.lock"))

	start := time.Now()
	st := mustFlushState(t, s)
	if waited := time.Since(start); waited > time.Second {
		t.Errorf("FlushState waited %v behind the lock, want no wait", waited)
	}
	if !st.LastFlush.Equal(at) {
		t.Errorf("LastFlush = %v, want %v", st.LastFlush, at)
	}
}

func TestFailureReasonIsCutToABound(t *testing.T) {
	s, _ := newStore(t)
	// A multi-byte rune straddles the bound, so a byte cut would split it.
	reason := strings.Repeat("a", 4095) + "é" + strings.Repeat("b", 10_000)
	if err := s.RecordFailure(time.Now(), reason); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	got := mustFlushState(t, s).FailureReason
	if got != strings.Repeat("a", 4095) {
		t.Errorf("FailureReason is %d bytes, want the 4095 bytes before the straddling rune", len(got))
	}
}

func TestCorruptFlushFileReadsAsZeroAndIsQuarantinedByTheNextWrite(t *testing.T) {
	for name, content := range map[string]string{
		"not json":      "{not json",
		"other version": `{"version": 2}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, stateDir := newStore(t)
			path := filepath.Join(stateDir, "flush.json")
			writeFile(t, path, content)

			if st := mustFlushState(t, s); !reflect.DeepEqual(st, usagestate.FlushState{}) {
				t.Errorf("FlushState over a corrupt file = %+v, want zero", st)
			}
			assertFileHolds(t, path, content)

			at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
			if err := s.RecordFlush(at); err != nil {
				t.Fatalf("RecordFlush over a corrupt file: %v", err)
			}
			if st := mustFlushState(t, s); !st.LastFlush.Equal(at) {
				t.Errorf("LastFlush = %v, want %v", st.LastFlush, at)
			}
			q := mustStats(t, s).Quarantined
			if len(q) != 1 || !strings.HasPrefix(q[0], path+".corrupt-") {
				t.Fatalf("Quarantined = %v, want the flush file", q)
			}
			assertFileHolds(t, q[0], content)
		})
	}
}

func TestRecordFlushReturnsErrBusyWhileAnotherHolderKeepsTheLock(t *testing.T) {
	s, stateDir := newStore(t)
	holdLock(t, filepath.Join(stateDir, "usage.lock"))
	if err := s.RecordFlush(time.Now()); !errors.Is(err, usagestate.ErrBusy) {
		t.Fatalf("RecordFlush under a held lock: err = %v, want ErrBusy", err)
	}
	assertAbsent(t, filepath.Join(stateDir, "flush.json"))
}
