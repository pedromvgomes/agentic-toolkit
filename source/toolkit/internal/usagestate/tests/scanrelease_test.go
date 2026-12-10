//go:build unix

package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
)

// holdScanReadThenCloseLock makes a call that reads the scan file wait on a
// FIFO there, closes the call's lock descriptor, then lets the read finish. It
// returns the call's error.
func holdScanReadThenCloseLock(t *testing.T, stateDir string, call func() error) error {
	t.Helper()
	fifo := filepath.Join(stateDir, "scan.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- call() }()

	deadline := time.Now().Add(10 * time.Second)
	for !closeLockDescriptor(stateDir) {
		if time.Now().After(deadline) {
			// Unblock the read so the call returns before the test ends.
			if w, err := os.OpenFile(fifo, os.O_WRONLY, 0); err == nil {
				_ = w.Close()
			}
			<-done
			t.Fatal("the lock descriptor was never found")
		}
		time.Sleep(time.Millisecond)
	}
	w, err := os.OpenFile(fifo, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open fifo: %v", err)
	}
	_ = w.Close()
	return <-done
}

func TestScanRecordsReturnsTheErrorOfReleasingTheLock(t *testing.T) {
	s, stateDir, _ := newStore(t)
	err := holdScanReadThenCloseLock(t, stateDir, func() error {
		_, err := s.ScanRecords()
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "release lock") {
		t.Errorf("ScanRecords = %v, want the release lock error", err)
	}
}

func TestPruneScanStampsReturnsTheErrorOfReleasingTheLock(t *testing.T) {
	s, stateDir, _ := newStore(t)
	err := holdScanReadThenCloseLock(t, stateDir, func() error {
		_, err := s.PruneScanStamps()
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "release lock") {
		t.Errorf("PruneScanStamps = %v, want the release lock error", err)
	}
}

func TestAScanEntryAtByteZeroDropsTheResumeDetailsItCarries(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	raw, err := json.Marshal(map[string]any{
		"version": 1,
		"files": map[string]any{file: map[string]any{
			"size": 12, "mtime_ns": 34, "resume_digest": "abc", "resume_stopped_ids": []string{"m1"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(stateDir, "scan.json"), string(raw))

	recs, err := s.ScanRecords()
	if err != nil {
		t.Fatalf("ScanRecords: %v", err)
	}
	if !reflect.DeepEqual(recs[file].Resume, usage.Resume{}) {
		t.Errorf("Resume = %+v, want the zero Resume", recs[file].Resume)
	}
}

func TestPruneScanStampsReturnsZeroWhenEveryTranscriptStillExists(t *testing.T) {
	s, _, tdir := newStore(t)
	mustStageScanned(t, s, transcript(t, tdir, "a.jsonl"), "msg_1")
	dropped, err := s.PruneScanStamps()
	if err != nil || dropped != 0 {
		t.Errorf("PruneScanStamps = (%d, %v), want (0, nil)", dropped, err)
	}
}
