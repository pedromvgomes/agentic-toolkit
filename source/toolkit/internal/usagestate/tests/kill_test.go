//go:build unix

package tests

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

const (
	killEnvDir   = "USAGESTATE_TEST_KILL_DIR"
	killEnvBound = "USAGESTATE_TEST_KILL_BOUND"
)

// TestHelperProcessKilledBetweenBatchWriteAndDrop is the body of a child
// process started by TestStagerKilledBeforeDroppingLeavesEveryFileWhole. It
// stages a batch that displaces the one already pending and sends itself
// SIGKILL once the new batch is written and before the old one is deleted.
// Run directly it does nothing.
func TestHelperProcessKilledBetweenBatchWriteAndDrop(t *testing.T) {
	dir := os.Getenv(killEnvDir)
	if dir == "" {
		return
	}
	bound, err := strconv.ParseInt(os.Getenv(killEnvBound), 10, 64)
	if err != nil {
		t.Fatalf("bound: %v", err)
	}
	kill := func() error {
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		select {}
	}
	s, err := usagestate.OpenWith(dir, bound, usagestate.Hooks{AfterBatchWrite: kill})
	if err != nil {
		t.Fatalf("OpenWith: %v", err)
	}
	if err := s.RecordFlush(time.Now()); err != nil {
		t.Fatalf("RecordFlush: %v", err)
	}
	if _, err := s.Stage(rows(idRange(4, 8)...)); err != nil {
		t.Fatalf("Stage: %v", err)
	}
	t.Fatal("the stager survived its own SIGKILL")
}

func TestStagerKilledBeforeDroppingLeavesEveryFileWhole(t *testing.T) {
	probe, stateDir := newStore(t)
	first := onePending(t, probe, idRange(0, 4)...)
	// One batch of four rows fits; two do not.
	bound := first.Bytes + first.Bytes/2

	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcessKilledBetweenBatchWriteAndDrop$", "-test.count=1")
	cmd.Env = append(os.Environ(), killEnvDir+"="+stateDir, killEnvBound+"="+strconv.FormatInt(bound, 10))
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("the stager was not killed: %v\n%s", err, out)
	}
	if ws, ok := exit.Sys().(syscall.WaitStatus); !ok || !ws.Signaled() || ws.Signal() != syscall.SIGKILL {
		t.Fatalf("the stager ended with %v, want SIGKILL\n%s", err, out)
	}

	// The kernel dropped the dead stager's lock, every file is whole, no
	// temporary file is left behind, and the batch it was to drop is still
	// pending beside the one it wrote.
	s, err := usagestate.Open(stateDir, bound)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	assertNoLeftovers(t, stateDir)
	assertNoLeftovers(t, filepath.Join(stateDir, "outbox"))
	st := mustStats(t, s)
	if st.PendingBatches != 2 || st.PendingRows != 8 || len(st.Quarantined) != 0 {
		t.Fatalf("after the kill: %+v, want both batches pending and nothing corrupt", st)
	}
	if fs := mustFlushState(t, s); fs.LastFlush.IsZero() {
		t.Error("the flush stamp written before the kill is gone")
	}

	// The next Stage brings the Outbox back within its bound, dropping both
	// older batches to fit its own.
	next := mustStage(t, s, rows(idRange(8, 12)...))
	if next.Staged != 4 || next.Dropped != 8 {
		t.Errorf("next Stage = %+v, want 4 staged and 8 dropped", next)
	}
	bs := mustPending(t, s)
	assertExactlyOnce(t, "pending", pendingIDs(t, bs), idRange(8, 12))
	if st := mustStats(t, s); st.PendingBytes > bound {
		t.Errorf("the Outbox holds %d bytes, want at most %d", st.PendingBytes, bound)
	}

	// Ingest answers the batch, rejecting one row.
	rejected := []usagestate.Rejected{{RequestID: "req_0008", Reason: "bad"}}
	if _, err := s.AckRejected(bs[0], rejected); err != nil {
		t.Fatalf("AckRejected: %v", err)
	}
	got := rejectedLog(t, stateDir)
	if len(got) != 1 || got[0].RequestID != "req_0008" || got[0].Batch != bs[0].ID {
		t.Errorf("rejected.log = %+v, want req_0008 of batch %s", got, bs[0].ID)
	}
}

func TestEveryStateOperationFailsWhenTheStateDirectoryIsAFile(t *testing.T) {
	s, stateDir := newStore(t)
	if err := os.RemoveAll(stateDir); err != nil {
		t.Fatalf("remove: %v", err)
	}
	writeFile(t, stateDir, "keep")

	if _, err := s.Stage(rows("req_1")); err == nil {
		t.Error("Stage returned no error")
	}
	if err := s.RecordFlush(time.Now()); err == nil {
		t.Error("RecordFlush returned no error")
	}
	if err := s.RecordFailure(time.Now(), "x"); err == nil {
		t.Error("RecordFailure returned no error")
	}
	if _, err := s.AckRejected(usagestate.Batch{Number: 1, ID: "x"}, []usagestate.Rejected{{RequestID: "m"}}); err == nil {
		t.Error("AckRejected returned no error")
	}
	assertFileHolds(t, stateDir, "keep")
}

func TestAFlushFileUnderADirectoryNameIsQuarantined(t *testing.T) {
	s, stateDir := newStore(t)
	flushPath := filepath.Join(stateDir, "flush.json")
	if err := os.Mkdir(flushPath, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if st, err := s.FlushState(); err != nil || !st.LastFlush.IsZero() {
		t.Errorf("FlushState over a directory = %+v, %v, want the zero state and no error", st, err)
	}
	if err := s.RecordFlush(time.Now()); err != nil {
		t.Fatalf("RecordFlush: %v", err)
	}
	if mustFlushState(t, s).LastFlush.IsZero() {
		t.Error("the stamp was not written once the directory was moved aside")
	}
	if q := mustStats(t, s).Quarantined; len(q) != 1 || !strings.HasPrefix(q[0], flushPath+".corrupt-") {
		t.Errorf("Stats.Quarantined = %v, want the directory under the flush file's name", q)
	}
}
