//go:build unix

package tests

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

const (
	killEnvDir  = "USAGESTATE_TEST_KILL_DIR"
	killEnvFile = "USAGESTATE_TEST_KILL_FILE"
)

// TestHelperProcessKilledBetweenBatchAndLedgerWrite is the body of a child
// process started by TestFlusherKilledBetweenBatchAndLedgerWriteLeavesTheStateConsistent.
// It stages rows with a scan stamp and sends itself SIGKILL once the batch is
// written and before the Ledger is. Run directly it does nothing.
func TestHelperProcessKilledBetweenBatchAndLedgerWrite(t *testing.T) {
	dir := os.Getenv(killEnvDir)
	if dir == "" {
		return
	}
	file := os.Getenv(killEnvFile)
	kill := func() error {
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		select {}
	}
	s, err := usagestate.OpenWith(dir, usagestate.Hooks{AfterBatchWrite: kill})
	if err != nil {
		t.Fatalf("OpenWith: %v", err)
	}
	if err := s.LogHook("flushing"); err != nil {
		t.Fatalf("LogHook: %v", err)
	}
	if err := s.RecordFlush(time.Now()); err != nil {
		t.Fatalf("RecordFlush: %v", err)
	}
	fi, err := os.Stat(file)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if _, err := s.StageScanned(file, usagestate.StampOf(fi), rows(idRange(0, 4)...)); err != nil {
		t.Fatalf("StageScanned: %v", err)
	}
	t.Fatal("the flusher survived its own SIGKILL")
}

func TestFlusherKilledBetweenBatchAndLedgerWriteLeavesTheStateConsistent(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	file := transcript(t, t.TempDir(), "a.jsonl")
	writeFile(t, file, "line\n")
	ids := idRange(0, 4)

	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcessKilledBetweenBatchAndLedgerWrite$", "-test.count=1")
	cmd.Env = append(os.Environ(), killEnvDir+"="+stateDir, killEnvFile+"="+file)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("the flusher was not killed: %v\n%s", err, out)
	}
	if ws, ok := exit.Sys().(syscall.WaitStatus); !ok || !ws.Signaled() || ws.Signal() != syscall.SIGKILL {
		t.Fatalf("the flusher ended with %v, want SIGKILL\n%s", err, out)
	}

	// The kernel dropped the dead flusher's lock, every file it replaced is
	// whole, and no temporary file is left behind.
	s, err := usagestate.Open(stateDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	assertNoLeftovers(t, stateDir)
	assertNoLeftovers(t, filepath.Join(stateDir, "outbox"))
	st := mustStats(t, s)
	if st.SentIDs != 0 || st.PendingRows != 4 || len(st.Quarantined) != 0 {
		t.Fatalf("after the kill: %+v, want 4 rows pending, none in the Ledger, nothing corrupt", st)
	}
	assertAbsent(t, filepath.Join(stateDir, "ledger.json"))
	if stamps := mustStamps(t, s); len(stamps) != 0 {
		t.Errorf("stamps after the kill = %v, want none, so the next scan parses the transcript", stamps)
	}
	if fs := mustFlushState(t, s); fs.LastFlush.IsZero() {
		t.Error("the flush stamp written before the kill is gone")
	}
	if lines := logLines(t, filepath.Join(stateDir, "hook.log")); len(lines) != 1 {
		t.Errorf("hook.log = %q, want the line written before the kill", lines)
	}

	// The next flush re-derives the same rows, stages none of them again,
	// records them all and stamps the transcript.
	next := mustStageScanned(t, s, file, append(ids, "msg_new")...)
	if next.Staged != 1 || next.Skipped != 4 {
		t.Errorf("next StageScanned = %+v, want only the new row staged", next)
	}
	assertExactlyOnce(t, "ledger", ledgerOnDisk(t, stateDir)[file], append(ids, "msg_new"))
	bs := mustPending(t, s)
	assertExactlyOnce(t, "pending", pendingIDs(t, bs, file), append(ids, "msg_new"))
	if mustStamps(t, s)[file] != stampOf(t, file) {
		t.Error("the next flush recorded no stamp")
	}

	// Ingest answers both batches, rejecting one row of the first.
	rejected := []usagestate.Rejected{{SessionID: "sess-1", MessageID: ids[0], Reason: "bad"}}
	for i, b := range bs {
		var rs []usagestate.Rejected
		if i == 0 {
			rs = rejected
		}
		if err := s.AckRejected(b, rs); err != nil {
			t.Fatalf("AckRejected: %v", err)
		}
	}
	if got := mustPending(t, s); len(got) != 0 {
		t.Errorf("pending after the acks = %d batches, want none", len(got))
	}
	got := rejectedLog(t, stateDir)
	if len(got) != 1 || got[0].MessageID != ids[0] || got[0].Batch != bs[0].ID {
		t.Errorf("rejected.log = %+v, want %s of batch %s", got, ids[0], bs[0].ID)
	}
}

func TestEveryAddedOperationFailsWhenTheStateDirectoryIsReplacedByAFile(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	if err := os.RemoveAll(stateDir); err != nil {
		t.Fatalf("remove: %v", err)
	}
	writeFile(t, stateDir, "keep")

	if _, err := s.StageScanned(file, stampOf(t, file), rows("msg_1")); err == nil {
		t.Error("StageScanned returned no error")
	}
	if _, err := s.ScanStamps(); err == nil {
		t.Error("ScanStamps returned no error")
	}
	if err := s.RecordFlush(time.Now()); err == nil {
		t.Error("RecordFlush returned no error")
	}
	if err := s.RecordFailure(time.Now(), "x"); err == nil {
		t.Error("RecordFailure returned no error")
	}
	if err := s.LogHook("x"); err == nil {
		t.Error("LogHook returned no error")
	}
	if err := s.AckRejected(usagestate.Batch{Number: 1, ID: "x"}, []usagestate.Rejected{{MessageID: "m"}}); err == nil {
		t.Error("AckRejected returned no error")
	}
	assertFileHolds(t, stateDir, "keep")
}

func TestStateFileUnderADirectoryNameIsQuarantinedLikeTheLedger(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	for _, name := range []string{"scan.json", "flush.json"} {
		if err := os.Mkdir(filepath.Join(stateDir, name), 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}
	if st, err := s.FlushState(); err != nil || !st.LastFlush.IsZero() {
		t.Errorf("FlushState over a directory = %+v, %v, want the zero state and no error", st, err)
	}
	if stamps, err := s.ScanStamps(); err != nil || len(stamps) != 0 {
		t.Errorf("ScanStamps over a directory = %v, %v, want no stamps and no error", stamps, err)
	}

	res := mustStageScanned(t, s, file, "msg_1")
	if err := s.RecordFlush(time.Now()); err != nil {
		t.Fatalf("RecordFlush: %v", err)
	}
	if mustStamps(t, s)[file] != stampOf(t, file) || mustFlushState(t, s).LastFlush.IsZero() {
		t.Error("the stamps were not written once the directories were moved aside")
	}
	scanPath := filepath.Join(stateDir, "scan.json")
	if len(res.Quarantined) != 1 || !strings.HasPrefix(res.Quarantined[0], scanPath+".corrupt-") {
		t.Errorf("StageScanned Quarantined = %v, want the directory under the scan file's name", res.Quarantined)
	}
	if q := mustStats(t, s).Quarantined; len(q) != 2 {
		t.Errorf("Stats.Quarantined = %v, want both directories", q)
	}
}
