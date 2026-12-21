//go:build unix

package tests

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// breakUsageLock puts a directory where the usage lock file goes, so every
// operation that takes the lock fails with an error other than ErrBusy.
func breakUsageLock(t *testing.T, stateDir string) {
	t.Helper()
	path := filepath.Join(stateDir, "usage.lock")
	_ = os.Remove(path)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

// readOnly makes dir unwritable for the rest of the test.
func readOnly(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

// readOnlyState makes the state directory unwritable for the rest of the
// test, its usage lock file created first so the lock is still taken.
func readOnlyState(t *testing.T, stateDir string) {
	t.Helper()
	writeFile(t, filepath.Join(stateDir, "usage.lock"), "")
	readOnly(t, stateDir)
}

// occupy puts a non-empty directory at path, which no file can be renamed
// over.
func occupy(t *testing.T, path string) {
	t.Helper()
	writeFile(t, filepath.Join(path, "occupied"), "")
}

// stagedBatch stages one batch and returns it with the path of its file.
func stagedBatch(t *testing.T) (*usagestate.Store, string, usagestate.Batch, string) {
	t.Helper()
	s, dir := newStore(t)
	mustStage(t, s, rows("m1"))
	bs := mustPending(t, s)
	if len(bs) != 1 {
		t.Fatalf("%d batches pending, want 1", len(bs))
	}
	entries, err := os.ReadDir(filepath.Join(dir, "outbox"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			return s, dir, bs[0], filepath.Join(dir, "outbox", e.Name())
		}
	}
	t.Fatal("no batch file in the Outbox")
	return nil, "", usagestate.Batch{}, ""
}

// replaceWithDir removes the file at path and puts a non-empty directory in
// its place.
func replaceWithDir(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	occupy(t, path)
}

func TestAckRejectedFailsWhenTheBatchFileCannotBeRead(t *testing.T) {
	s, _, b, file := stagedBatch(t)
	replaceWithDir(t, file)

	if _, err := s.AckRejected(b, []usagestate.Rejected{{RequestID: "m1", Reason: "bad"}}); err == nil {
		t.Error("AckRejected returned no error")
	}
}

func TestAnIdentifierCutInsideARuneIsCutBeforeIt(t *testing.T) {
	s, dir, b, _ := stagedBatch(t)
	long := strings.Repeat("é", 200)

	if _, err := s.AckRejected(b, []usagestate.Rejected{{RequestID: long, Reason: "bad"}}); err != nil {
		t.Fatal(err)
	}
	logged, err := os.ReadFile(filepath.Join(dir, "rejected.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(logged) {
		t.Errorf("rejected.log is not valid UTF-8: %q", logged)
	}
}

func TestALogThatCannotBeRotatedIsNotWrittenPastItsBound(t *testing.T) {
	s, dir, b, _ := stagedBatch(t)
	log := filepath.Join(dir, "rejected.log")
	writeFile(t, log, strings.Repeat("x", 256<<10-1)+"\n")
	occupy(t, log+".1")

	if _, err := s.AckRejected(b, []usagestate.Rejected{{RequestID: "m1", Reason: "bad"}}); err == nil {
		t.Error("AckRejected returned no error")
	}
	if fi, err := os.Stat(log); err != nil || fi.Size() != 256<<10 {
		t.Errorf("rejected.log = %v, %v; want it left at its bound", fi, err)
	}
}

func TestALogThatIsNotARegularFileIsRefused(t *testing.T) {
	s, dir, b, _ := stagedBatch(t)
	if err := syscall.Mkfifo(filepath.Join(dir, "rejected.log"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AckRejected(b, []usagestate.Rejected{{RequestID: "m1", Reason: "bad"}}); err == nil {
		t.Error("AckRejected into a FIFO returned no error")
	}
}

func TestStageFailsWhenTheOutboxCannotBeWritten(t *testing.T) {
	s, dir := newStore(t)
	mustStage(t, s, rows("m1"))
	readOnly(t, filepath.Join(dir, "outbox"))

	if _, err := s.Stage(rows("m2")); err == nil {
		t.Error("Stage returned no error")
	}
}

func TestBindFailsWithoutTheUsageLock(t *testing.T) {
	s, dir, b, _ := stagedBatch(t)
	breakUsageLock(t, dir)
	if _, _, err := s.Bind(b, "dest"); err == nil {
		t.Error("Bind returned no error")
	}
}

func TestBindFailsWhenTheBatchFileCannotBeRead(t *testing.T) {
	s, _, b, file := stagedBatch(t)
	replaceWithDir(t, file)
	if _, _, err := s.Bind(b, "dest"); err == nil {
		t.Error("Bind returned no error")
	}
}

func TestBindReportsABatchFileThatIsNotJSONAsGone(t *testing.T) {
	s, _, b, file := stagedBatch(t)
	writeFile(t, file, "not json")
	if _, ok, err := s.Bind(b, "dest"); err != nil || ok {
		t.Errorf("Bind = %v, %v; want the batch reported gone", ok, err)
	}
}

func TestBindingABatchToItsOwnDestinationAgainKeepsIt(t *testing.T) {
	s, _, b, file := stagedBatch(t)
	bound, ok, err := s.Bind(b, "dest")
	if err != nil || !ok {
		t.Fatalf("Bind = %v, %v", ok, err)
	}
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	again, ok, err := s.Bind(bound, "dest")
	if err != nil || !ok || again.Destination != "dest" {
		t.Errorf("Bind again = %+v, %v, %v; want the batch bound to dest", again, ok, err)
	}
	if after, err := os.ReadFile(file); err != nil || string(after) != string(before) {
		t.Errorf("the batch file changed on binding it to its own destination: %v", err)
	}
}

func TestRecordingAFlushFailsWhenTheOutboxCannotBeRead(t *testing.T) {
	s, dir := newStore(t)
	writeFile(t, filepath.Join(dir, "outbox"), "")
	if _, err := s.RecordFlushIfDrained(time.Now()); err == nil {
		t.Error("RecordFlushIfDrained returned no error")
	}
}

func TestRecordingAFailureFailsWithoutTheUsageLock(t *testing.T) {
	s, dir := newStore(t)
	breakUsageLock(t, dir)
	if err := s.RecordFailure(time.Now(), "reason"); err == nil {
		t.Error("RecordFailure returned no error")
	}
}

func TestRecordingAFailureFailsWhenACorruptFlushFileCannotBeMovedAside(t *testing.T) {
	s, dir := newStore(t)
	writeFile(t, filepath.Join(dir, "flush.json"), "not json")
	readOnlyState(t, dir)

	if err := s.RecordFailure(time.Now(), "reason"); err == nil {
		t.Error("RecordFailure returned no error")
	}
}

func TestRecordingAFailureFailsWhenAnUnreadableFlushFileCannotBeMovedAside(t *testing.T) {
	s, dir := newStore(t)
	occupy(t, filepath.Join(dir, "flush.json"))
	readOnlyState(t, dir)

	if err := s.RecordFailure(time.Now(), "reason"); err == nil {
		t.Error("RecordFailure returned no error")
	}
}
