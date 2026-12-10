//go:build unix

package tests

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// closeLockDescriptor closes the descriptor a Store holds on the lock file in
// stateDir, found by the file's identity, so that releasing the lock fails. It
// reports whether the descriptor was found.
func closeLockDescriptor(stateDir string) bool {
	var want syscall.Stat_t
	if err := syscall.Stat(filepath.Join(stateDir, "usage.lock"), &want); err != nil {
		return false
	}
	for fd := 3; fd < 1024; fd++ {
		var got syscall.Stat_t
		if err := syscall.Fstat(fd, &got); err != nil {
			continue
		}
		if got.Dev == want.Dev && got.Ino == want.Ino {
			return syscall.Close(fd) == nil
		}
	}
	return false
}

func TestAckRejectedReturnsTheErrorOfReleasingTheLock(t *testing.T) {
	_, stateDir, b, _ := stagedBatch(t)
	s, err := usagestate.OpenWith(stateDir, usagestate.Hooks{AfterRejectLog: func() error {
		if !closeLockDescriptor(stateDir) {
			t.Error("the lock descriptor was not found")
		}
		return nil
	}})
	if err != nil {
		t.Fatalf("OpenWith: %v", err)
	}

	err = s.AckRejected(b, []usagestate.Rejected{{SessionID: "s", MessageID: "m1", Reason: "bad"}})
	if err == nil || !strings.Contains(err.Error(), "release lock") {
		t.Errorf("AckRejected = %v, want the release lock error", err)
	}
}

func TestAFlushStampReturnsTheErrorOfReleasingTheLock(t *testing.T) {
	s, stateDir, _ := newStore(t)
	// A FIFO at the stamp path holds the update inside its read, with the lock
	// taken, until a writer opens it.
	fifo := filepath.Join(stateDir, "flush.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- s.RecordFlush(time.Now()) }()

	deadline := time.Now().Add(10 * time.Second)
	for !closeLockDescriptor(stateDir) {
		if time.Now().After(deadline) {
			t.Fatal("the lock descriptor was never found")
		}
		time.Sleep(time.Millisecond)
	}
	w, err := os.OpenFile(fifo, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open fifo: %v", err)
	}
	_ = w.Close()

	err = <-done
	if err == nil || !strings.Contains(err.Error(), "release lock") {
		t.Errorf("RecordFlush = %v, want the release lock error", err)
	}
}

func TestRecordFlushIfDrainedWritesNoStampFileWhileABatchIsPending(t *testing.T) {
	s, stateDir, transcripts := newStore(t)
	mustStage(t, s, transcript(t, transcripts, "a.jsonl"), rows("msg_1"))

	drained, err := s.RecordFlushIfDrained(time.Now())
	if err != nil {
		t.Fatalf("RecordFlushIfDrained: %v", err)
	}
	if drained {
		t.Error("RecordFlushIfDrained = true with a batch pending, want false")
	}
	if _, err := os.Stat(filepath.Join(stateDir, "flush.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stat flush.json: err = %v, want it absent", err)
	}
}
