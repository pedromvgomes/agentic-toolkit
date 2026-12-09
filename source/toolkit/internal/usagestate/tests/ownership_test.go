//go:build unix

package tests

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// symlinkTo replaces path with a symlink to a file outside stateDir holding
// "keep", and returns that file's path.
func symlinkTo(t *testing.T, path string) string {
	t.Helper()
	target := filepath.Join(t.TempDir(), "elsewhere")
	writeFile(t, target, "keep")
	if err := os.Symlink(target, path); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	return target
}

func TestLogHookRefusesASymlinkedHookLogAndLeavesItsTargetAlone(t *testing.T) {
	s, stateDir, _ := newStore(t)
	target := symlinkTo(t, filepath.Join(stateDir, "hook.log"))

	if err := s.LogHook("skipped"); err == nil {
		t.Fatal("LogHook through a symlinked hook.log returned no error")
	}
	assertFileHolds(t, target, "keep")
}

func TestAckRejectedRefusesASymlinkedRejectedLogAndKeepsTheBatchPending(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	b := onePending(t, s, file, "msg_1")
	target := symlinkTo(t, filepath.Join(stateDir, "rejected.log"))

	if err := s.AckRejected(b, []usagestate.Rejected{{SessionID: "sess-1", MessageID: "msg_1", Reason: "bad"}}); err == nil {
		t.Fatal("AckRejected through a symlinked rejected.log returned no error")
	}
	assertFileHolds(t, target, "keep")
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s), file), []string{"msg_1"})
}

func TestLogHookRefusesASymlinkedLogLock(t *testing.T) {
	s, stateDir, _ := newStore(t)
	target := symlinkTo(t, filepath.Join(stateDir, "log.lock"))

	if err := s.LogHook("skipped"); err == nil {
		t.Fatal("LogHook through a symlinked log.lock returned no error")
	}
	assertFileHolds(t, target, "keep")
	assertAbsent(t, filepath.Join(stateDir, "hook.log"))
}

func TestOpenRefusesAStateDirectoryWritableByOtherAccounts(t *testing.T) {
	for _, mode := range []os.FileMode{0o720, 0o702, 0o777} {
		dir := filepath.Join(t.TempDir(), "state")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatalf("chmod: %v", err)
		}

		if _, err := usagestate.Open(dir); err == nil {
			t.Errorf("Open of a state directory with mode %#o returned no error", mode)
		}
	}
}

func TestEveryWriteFailsOnceTheStateDirectoryBecomesGroupWritable(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	if err := os.Chmod(stateDir, 0o770); err != nil {
		t.Fatalf("chmod: %v", err)
	}

	if _, err := s.Stage(file, rows("msg_1")); err == nil {
		t.Error("Stage in a group-writable state directory returned no error")
	}
	if err := s.LogHook("skipped"); err == nil {
		t.Error("LogHook in a group-writable state directory returned no error")
	}
	assertAbsent(t, filepath.Join(stateDir, "ledger.json"))
	assertAbsent(t, filepath.Join(stateDir, "hook.log"))
}

func TestOpenRefusesAStateDirectoryThatIsASymlink(t *testing.T) {
	actual := filepath.Join(t.TempDir(), "actual")
	if err := os.Mkdir(actual, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Symlink(actual, dir); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	if _, err := usagestate.Open(dir); err == nil {
		t.Error("Open of a symlinked state directory returned no error")
	}
}

func TestAnExistingOwnerOnlyStateDirectoryIsUsed(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	s, err := usagestate.Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	file := transcript(t, t.TempDir(), "a.jsonl")

	mustStage(t, s, file, rows("msg_1"))
	if err := s.LogHook("ran"); err != nil {
		t.Fatalf("LogHook: %v", err)
	}
	b := mustPending(t, s)
	if len(b) != 1 {
		t.Fatalf("pending = %d batches, want 1", len(b))
	}
	if err := s.AckRejected(b[0], []usagestate.Rejected{{SessionID: "sess-1", MessageID: "msg_1", Reason: "bad"}}); err != nil {
		t.Fatalf("AckRejected: %v", err)
	}
	if got := len(rejectedLog(t, dir)); got != 1 {
		t.Errorf("rejected.log holds %d entries, want 1", got)
	}
	if got := len(logLines(t, filepath.Join(dir, "hook.log"))); got != 1 {
		t.Errorf("hook.log holds %d lines, want 1", got)
	}
}

func TestPendingRefusesAnOutboxWritableByOtherAccounts(t *testing.T) {
	for _, mode := range []os.FileMode{0o720, 0o702, 0o777} {
		s, stateDir, tdir := newStore(t)
		mustStage(t, s, transcript(t, tdir, "a.jsonl"), rows("msg_1"))
		outbox := filepath.Join(stateDir, "outbox")
		if err := os.Chmod(outbox, mode); err != nil {
			t.Fatalf("chmod: %v", err)
		}

		if b, err := s.Pending(); err == nil {
			t.Errorf("Pending over an Outbox with mode %#o returned %d batches and no error", mode, len(b))
		}
	}
}

func TestPendingRefusesAnOutboxThatIsASymlink(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	mustStage(t, s, transcript(t, tdir, "a.jsonl"), rows("msg_1"))
	outbox := filepath.Join(stateDir, "outbox")
	moved := filepath.Join(t.TempDir(), "outbox")
	if err := os.Rename(outbox, moved); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := os.Symlink(moved, outbox); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	if _, err := s.Pending(); err == nil {
		t.Error("Pending through a symlinked Outbox returned no error")
	}
}

func TestPendingReadsAnOwnerOnlyOutbox(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	mustStage(t, s, file, rows("msg_1"))
	fi, err := os.Lstat(filepath.Join(stateDir, "outbox"))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o700 {
		t.Fatalf("Outbox mode = %#o, want 0700", perm)
	}

	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s), file), []string{"msg_1"})
}
