//go:build unix

package tests

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// logLimit mirrors the bound the package documents for each log.
const logLimit = 256 << 10

// rejectedLine is one line of rejected.log as the package documents it.
type rejectedLine struct {
	At        string `json:"at"`
	Batch     string `json:"batch"`
	RequestID string `json:"request_id"`
	Reason    string `json:"reason"`
}

// logLines reads path and splits it into lines, failing unless it ends in a
// newline. A missing file has no lines.
func logLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if len(raw) == 0 {
		return nil
	}
	if raw[len(raw)-1] != '\n' {
		t.Fatalf("%s does not end in a newline", path)
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
}

// rejectedLog parses every line of stateDir's rejected.log.
func rejectedLog(t *testing.T, stateDir string) []rejectedLine {
	t.Helper()
	var out []rejectedLine
	for _, l := range logLines(t, filepath.Join(stateDir, "rejected.log")) {
		var e rejectedLine
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatalf("rejected.log line %q is not JSON: %v", l, err)
		}
		out = append(out, e)
	}
	return out
}

// onePending stages ids and returns the one batch they land in.
func onePending(t *testing.T, s *usagestate.Store, ids ...string) usagestate.Batch {
	t.Helper()
	mustStage(t, s, rows(ids...))
	bs := mustPending(t, s)
	if len(bs) != 1 {
		t.Fatalf("pending = %d batches, want 1", len(bs))
	}
	return bs[0]
}

func TestAckRejectedLogsEachRejectedRowAndRemovesTheBatch(t *testing.T) {
	s, stateDir := newStore(t)
	b := onePending(t, s, "req_1", "req_2", "req_3")

	rejected := []usagestate.Rejected{
		{RequestID: "req_2", Reason: "model: unknown"},
		{RequestID: "req_3", Reason: "no timestamp"},
	}
	if _, err := s.AckRejected(b, rejected); err != nil {
		t.Fatalf("AckRejected: %v", err)
	}
	if bs := mustPending(t, s); len(bs) != 0 {
		t.Errorf("pending after AckRejected = %d batches, want none", len(bs))
	}
	got := rejectedLog(t, stateDir)
	if len(got) != 2 {
		t.Fatalf("rejected.log = %+v, want 2 lines", got)
	}
	for i, r := range rejected {
		e := got[i]
		if e.Batch != b.ID || e.RequestID != r.RequestID || e.Reason != r.Reason {
			t.Errorf("line %d = %+v, want %+v of batch %s", i, e, r, b.ID)
		}
		if _, err := time.Parse(time.RFC3339, e.At); err != nil {
			t.Errorf("line %d at = %q, want an RFC 3339 time", i, e.At)
		}
	}
	if fi, err := os.Stat(filepath.Join(stateDir, "rejected.log")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("rejected.log = %v, %v; want mode 0600", fi, err)
	}
}

func TestAckWithNoRejectsWritesNoLog(t *testing.T) {
	s, stateDir := newStore(t)
	if _, err := s.AckRejected(onePending(t, s, "req_1"), nil); err != nil {
		t.Fatalf("AckRejected: %v", err)
	}
	assertAbsent(t, filepath.Join(stateDir, "rejected.log"))
}

func TestAckRejectedOfAnAlreadyAcknowledgedBatchLogsNothing(t *testing.T) {
	s, stateDir := newStore(t)
	b := onePending(t, s, "req_1")
	rejected := []usagestate.Rejected{{RequestID: "req_1", Reason: "bad"}}

	if _, err := s.AckRejected(b, rejected); err != nil {
		t.Fatalf("first AckRejected: %v", err)
	}
	if _, err := s.AckRejected(b, rejected); err != nil {
		t.Fatalf("second AckRejected: %v", err)
	}
	if got := rejectedLog(t, stateDir); len(got) != 1 {
		t.Errorf("rejected.log = %+v, want the reject logged once", got)
	}
}

func TestAckRejectedThatCannotLogKeepsTheBatchPending(t *testing.T) {
	s, stateDir := newStore(t)
	b := onePending(t, s, "req_1")
	if err := os.Mkdir(filepath.Join(stateDir, "rejected.log"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	if gone, err := s.AckRejected(b, []usagestate.Rejected{{RequestID: "req_1", Reason: "bad"}}); err == nil || gone != 0 {
		t.Fatalf("AckRejected with an unwritable log = %d, %v; want 0 and an error", gone, err)
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s)), []string{"req_1"})
}

func TestAckRejectedInterruptedAfterLoggingLogsAgainAndNeverLoses(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	crash := errors.New("simulated crash")
	crashing, err := usagestate.OpenWith(stateDir, testBound, usagestate.Hooks{AfterRejectLog: func() error { return crash }})
	if err != nil {
		t.Fatalf("OpenWith: %v", err)
	}
	b := onePending(t, crashing, "req_1")
	rejected := []usagestate.Rejected{{RequestID: "req_1", Reason: "bad"}}

	if gone, err := crashing.AckRejected(b, rejected); !errors.Is(err, crash) || gone != 0 {
		t.Fatalf("AckRejected = %d, %v; want 0 and the hook's error", gone, err)
	}
	s, err := usagestate.Open(stateDir, testBound)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got := rejectedLog(t, stateDir); len(got) != 1 {
		t.Errorf("rejected.log after the crash = %+v, want the reject logged", got)
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s)), []string{"req_1"})

	if _, err := s.AckRejected(b, rejected); err != nil {
		t.Fatalf("AckRejected: %v", err)
	}
	if got := rejectedLog(t, stateDir); len(got) != 2 {
		t.Errorf("rejected.log after the retry = %+v, want the reject logged again", got)
	}
	if bs := mustPending(t, s); len(bs) != 0 {
		t.Errorf("pending after the retry = %d batches, want none", len(bs))
	}
}

func TestRejectReasonIsCutToABound(t *testing.T) {
	s, stateDir := newStore(t)
	b := onePending(t, s, "req_1")
	if _, err := s.AckRejected(b, []usagestate.Rejected{{RequestID: "req_1", Reason: strings.Repeat("r", 10_000)}}); err != nil {
		t.Fatalf("AckRejected: %v", err)
	}
	if got := rejectedLog(t, stateDir); len(got) != 1 || len(got[0].Reason) != 4096 {
		t.Errorf("rejected.log = %d lines, want one with the reason cut to 4096 bytes", len(got))
	}
}

func TestAckRejectedReturnsErrBusyWhileAnotherHolderKeepsTheLogLock(t *testing.T) {
	s, stateDir := newStore(t)
	b := onePending(t, s, "req_1")
	holdLock(t, filepath.Join(stateDir, "log.lock"))
	if gone, err := s.AckRejected(b, []usagestate.Rejected{{RequestID: "req_1", Reason: "bad"}}); !errors.Is(err, usagestate.ErrBusy) || gone != 0 {
		t.Errorf("AckRejected under a held log lock = %d, %v; want 0 and ErrBusy", gone, err)
	}
	assertAbsent(t, filepath.Join(stateDir, "rejected.log"))
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s)), []string{"req_1"})
}

func TestAckRejectedReturnsErrBusyAndCountsNothingGoneWhileAnotherHolderKeepsTheStoreLock(t *testing.T) {
	s, stateDir := newStore(t)
	b := onePending(t, s, "req_1")
	holdLock(t, filepath.Join(stateDir, "usage.lock"))
	if gone, err := s.AckRejected(b, []usagestate.Rejected{{RequestID: "req_1", Reason: "bad"}}); !errors.Is(err, usagestate.ErrBusy) || gone != 0 {
		t.Errorf("AckRejected under a held store lock = %d, %v; want 0 and ErrBusy", gone, err)
	}
	assertAbsent(t, filepath.Join(stateDir, "rejected.log"))
}

func TestAckRejectedThatCannotReadItsBatchLogsNothingAndCountsNothingGone(t *testing.T) {
	s, stateDir := newStore(t)
	b := onePending(t, s, "req_1")
	path := filepath.Join(stateDir, "outbox", fmt.Sprintf("%08d.json", b.Number))
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	if gone, err := s.AckRejected(b, []usagestate.Rejected{{RequestID: "req_1", Reason: "bad"}}); err == nil || gone != 0 {
		t.Fatalf("AckRejected of an unreadable batch = %d, %v; want 0 and an error", gone, err)
	}
	assertAbsent(t, filepath.Join(stateDir, "rejected.log"))
}

func TestATornLastLineIsEndedBeforeTheNextEntry(t *testing.T) {
	s, stateDir := newStore(t)
	b := onePending(t, s, "req_1")
	path := filepath.Join(stateDir, "rejected.log")
	writeFile(t, path, `{"at":"2026-12-06T10:00:00Z","req`)

	if _, err := s.AckRejected(b, []usagestate.Rejected{{RequestID: "req_1", Reason: "whole"}}); err != nil {
		t.Fatalf("AckRejected: %v", err)
	}
	lines := logLines(t, path)
	if len(lines) != 2 || lines[0] != `{"at":"2026-12-06T10:00:00Z","req` || !strings.Contains(lines[1], `"reason":"whole"`) {
		t.Errorf("rejected.log = %q, want the torn line and the new entry on lines of their own", lines)
	}
}

func TestRejectedIdentifiersAreCutToABoundAndStayDistinguishable(t *testing.T) {
	s, stateDir := newStore(t)
	b := onePending(t, s, "req_1")
	long := strings.Repeat("i", 2*logLimit)
	rejected := []usagestate.Rejected{
		{RequestID: long + "a", Reason: "r"},
		{RequestID: long + "b", Reason: "r"},
	}
	if _, err := s.AckRejected(b, rejected); err != nil {
		t.Fatalf("AckRejected: %v", err)
	}
	got := rejectedLog(t, stateDir)
	if len(got) != 2 {
		t.Fatalf("rejected.log = %d lines, want 2", len(got))
	}
	for _, l := range got {
		if len(l.RequestID) != 256 {
			t.Errorf("the identifier is %d bytes, want it cut to 256", len(l.RequestID))
		}
	}
	if got[0].RequestID == got[1].RequestID {
		t.Error("two long identifiers sharing a prefix were cut to the same text")
	}
	fi, err := os.Stat(filepath.Join(stateDir, "rejected.log"))
	if err != nil || fi.Size() > logLimit {
		t.Errorf("rejected.log = %v, %v, want at most %d bytes", fi, err, logLimit)
	}
}

func TestTheLogIsCappedWithOneRotatedGeneration(t *testing.T) {
	s, stateDir := newStore(t)
	rejLog := filepath.Join(stateDir, "rejected.log")

	// Each entry is about 4 KiB, so 300 of them fill the log more than twice
	// over and the first generation is rotated out entirely.
	reason := strings.Repeat("r", 4000)
	for i := range 3 {
		b := onePending(t, s, idRange(i*100, i*100+100)...)
		var rejected []usagestate.Rejected
		for _, r := range b.Rows {
			rejected = append(rejected, usagestate.Rejected{RequestID: r.RequestID, Reason: reason})
		}
		if _, err := s.AckRejected(b, rejected); err != nil {
			t.Fatalf("AckRejected %d: %v", i, err)
		}
	}

	for _, p := range []string{rejLog, rejLog + ".1"} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		if fi.Size() > logLimit {
			t.Errorf("%s holds %d bytes, want at most %d", p, fi.Size(), logLimit)
		}
	}
	assertAbsent(t, rejLog+".2")

	idOf := func(line string) int {
		t.Helper()
		var e rejectedLine
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("parse %.60q: %v", line, err)
		}
		var n int
		if _, err := fmt.Sscanf(e.RequestID, "req_%04d", &n); err != nil {
			t.Fatalf("parse %q: %v", e.RequestID, err)
		}
		return n
	}
	current := logLines(t, rejLog)
	rotated := logLines(t, rejLog+".1")
	if last := idOf(current[len(current)-1]); last != 299 {
		t.Errorf("rejected.log ends with req_%04d, want the last entry req_0299", last)
	}
	if idOf(rotated[0]) == 0 {
		t.Error("the first entry survived two rotations")
	}
	// The rotated generation runs straight on into the current one.
	if lastRotated, firstCurrent := idOf(rotated[len(rotated)-1]), idOf(current[0]); firstCurrent != lastRotated+1 {
		t.Errorf("rejected.log.1 ends at req_%04d and rejected.log starts at req_%04d, want no gap", lastRotated, firstCurrent)
	}
	assertNoLeftovers(t, stateDir)
}

func TestLogRejectedLogsRowsUnderNoBatchAndLeavesTheOutbox(t *testing.T) {
	s, stateDir := newStore(t)
	if err := s.LogRejected(nil); err != nil {
		t.Fatalf("LogRejected(nil): %v", err)
	}
	assertAbsent(t, filepath.Join(stateDir, "usage.lock"))
	assertAbsent(t, filepath.Join(stateDir, "rejected.log"))

	onePending(t, s, "req_1")
	if err := s.LogRejected([]usagestate.Rejected{{RequestID: "req_2", Reason: "nope"}}); err != nil {
		t.Fatalf("LogRejected: %v", err)
	}
	got := rejectedLog(t, stateDir)
	if len(got) != 1 || got[0].Batch != "" || got[0].RequestID != "req_2" || got[0].Reason != "nope" || got[0].At == "" {
		t.Errorf("rejected.log = %+v, want req_2 rejected as nope under no batch", got)
	}
	if bs := mustPending(t, s); len(bs) != 1 {
		t.Errorf("pending = %d batches, want 1", len(bs))
	}
}
