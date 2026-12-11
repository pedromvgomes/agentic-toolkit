//go:build unix

package tests

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	SessionID string `json:"session_id"`
	MessageID string `json:"message_id"`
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
func onePending(t *testing.T, s *usagestate.Store, file string, ids ...string) usagestate.Batch {
	t.Helper()
	mustStage(t, s, file, rows(ids...))
	bs := mustPending(t, s)
	if len(bs) != 1 {
		t.Fatalf("pending = %d batches, want 1", len(bs))
	}
	return bs[0]
}

func TestAckRejectedLogsEachRejectedRowAndRemovesTheBatch(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	b := onePending(t, s, file, "msg_1", "msg_2", "msg_3")

	rejected := []usagestate.Rejected{
		{SessionID: "sess-1", MessageID: "msg_2", Reason: "model: unknown"},
		{SessionID: "sess-1", MessageID: "msg_3", Reason: "no timestamp"},
	}
	if err := s.AckRejected(b, rejected); err != nil {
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
		if e.Batch != b.ID || e.SessionID != r.SessionID || e.MessageID != r.MessageID || e.Reason != r.Reason {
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
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	if err := s.AckRejected(onePending(t, s, file, "msg_1"), nil); err != nil {
		t.Fatalf("AckRejected: %v", err)
	}
	assertAbsent(t, filepath.Join(stateDir, "rejected.log"))
}

func TestAckRejectedOfAnAlreadyAcknowledgedBatchLogsNothing(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	b := onePending(t, s, file, "msg_1")
	rejected := []usagestate.Rejected{{SessionID: "sess-1", MessageID: "msg_1", Reason: "bad"}}

	if err := s.AckRejected(b, rejected); err != nil {
		t.Fatalf("first AckRejected: %v", err)
	}
	if err := s.AckRejected(b, rejected); err != nil {
		t.Fatalf("second AckRejected: %v", err)
	}
	if got := rejectedLog(t, stateDir); len(got) != 1 {
		t.Errorf("rejected.log = %+v, want the reject logged once", got)
	}
}

func TestAckRejectedThatCannotLogKeepsTheBatchPending(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	b := onePending(t, s, file, "msg_1")
	if err := os.Mkdir(filepath.Join(stateDir, "rejected.log"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	if err := s.AckRejected(b, []usagestate.Rejected{{SessionID: "sess-1", MessageID: "msg_1", Reason: "bad"}}); err == nil {
		t.Fatal("AckRejected with an unwritable log returned no error")
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s), file), []string{"msg_1"})
}

func TestAckRejectedInterruptedAfterLoggingLogsAgainAndNeverLoses(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	file := transcript(t, t.TempDir(), "a.jsonl")
	crash := errors.New("simulated crash")
	crashing, err := usagestate.OpenWith(stateDir, usagestate.Hooks{AfterRejectLog: func() error { return crash }})
	if err != nil {
		t.Fatalf("OpenWith: %v", err)
	}
	b := onePending(t, crashing, file, "msg_1")
	rejected := []usagestate.Rejected{{SessionID: "sess-1", MessageID: "msg_1", Reason: "bad"}}

	if err := crashing.AckRejected(b, rejected); !errors.Is(err, crash) {
		t.Fatalf("AckRejected err = %v, want the hook's error", err)
	}
	s, err := usagestate.Open(stateDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got := rejectedLog(t, stateDir); len(got) != 1 {
		t.Errorf("rejected.log after the crash = %+v, want the reject logged", got)
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s), file), []string{"msg_1"})

	if err := s.AckRejected(b, rejected); err != nil {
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
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	b := onePending(t, s, file, "msg_1")
	if err := s.AckRejected(b, []usagestate.Rejected{{SessionID: "sess-1", MessageID: "msg_1", Reason: strings.Repeat("r", 10_000)}}); err != nil {
		t.Fatalf("AckRejected: %v", err)
	}
	if got := rejectedLog(t, stateDir); len(got) != 1 || len(got[0].Reason) != 4096 {
		t.Errorf("rejected.log = %d lines, want one with the reason cut to 4096 bytes", len(got))
	}
}

func TestLogHookWritesOneTimestampedLinePerMessage(t *testing.T) {
	s, stateDir, _ := newStore(t)
	if err := s.LogHook("first\nsecond line"); err != nil {
		t.Fatalf("LogHook: %v", err)
	}
	if err := s.LogHook("third"); err != nil {
		t.Fatalf("LogHook: %v", err)
	}
	lines := logLines(t, filepath.Join(stateDir, "hook.log"))
	if len(lines) != 2 {
		t.Fatalf("hook.log = %q, want 2 lines", lines)
	}
	for i, want := range []string{"first second line", "third"} {
		at, msg, ok := strings.Cut(lines[i], " ")
		if !ok || msg != want {
			t.Errorf("line %d = %q, want a timestamp then %q", i, lines[i], want)
		}
		if _, err := time.Parse(time.RFC3339, at); err != nil {
			t.Errorf("line %d starts with %q, want an RFC 3339 time", i, at)
		}
	}
}

func TestLogHookWritesWhileAnotherHolderKeepsTheUsageLock(t *testing.T) {
	s, stateDir, _ := newStore(t)
	holdLock(t, filepath.Join(stateDir, "usage.lock"))

	start := time.Now()
	if err := s.LogHook("skipped: busy"); err != nil {
		t.Fatalf("LogHook under a held usage lock: %v", err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Errorf("LogHook waited %v behind the usage lock, want no wait", waited)
	}
	if lines := logLines(t, filepath.Join(stateDir, "hook.log")); len(lines) != 1 {
		t.Errorf("hook.log = %q, want 1 line", lines)
	}
}

func TestLogHookReturnsErrBusyWhileAnotherHolderKeepsTheLogLock(t *testing.T) {
	s, stateDir, _ := newStore(t)
	holdLock(t, filepath.Join(stateDir, "log.lock"))
	if err := s.LogHook("x"); !errors.Is(err, usagestate.ErrBusy) {
		t.Errorf("LogHook under a held log lock: err = %v, want ErrBusy", err)
	}
	assertAbsent(t, filepath.Join(stateDir, "hook.log"))
}

func TestATornLastLineIsEndedBeforeTheNextEntry(t *testing.T) {
	s, stateDir, _ := newStore(t)
	path := filepath.Join(stateDir, "hook.log")
	writeFile(t, path, "2026-12-06T10:00:00Z cut sh")

	if err := s.LogHook("whole"); err != nil {
		t.Fatalf("LogHook: %v", err)
	}
	lines := logLines(t, path)
	if len(lines) != 2 || lines[0] != "2026-12-06T10:00:00Z cut sh" || !strings.HasSuffix(lines[1], " whole") {
		t.Errorf("hook.log = %q, want the torn line and the new entry on lines of their own", lines)
	}
}

func TestRejectedIdentifiersAreCutToABoundAndStayDistinguishable(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	b := onePending(t, s, file, "msg_1")
	long := strings.Repeat("i", 2*logLimit)
	rejected := []usagestate.Rejected{
		{SessionID: long + "a", MessageID: long + "a", Reason: "r"},
		{SessionID: long + "b", MessageID: long + "b", Reason: "r"},
	}
	if err := s.AckRejected(b, rejected); err != nil {
		t.Fatalf("AckRejected: %v", err)
	}
	got := rejectedLog(t, stateDir)
	if len(got) != 2 {
		t.Fatalf("rejected.log = %d lines, want 2", len(got))
	}
	for _, l := range got {
		if len(l.SessionID) != 256 || len(l.MessageID) != 256 {
			t.Errorf("identifiers are %d and %d bytes, want both cut to 256", len(l.SessionID), len(l.MessageID))
		}
	}
	if got[0].MessageID == got[1].MessageID || got[0].SessionID == got[1].SessionID {
		t.Error("two long identifiers sharing a prefix were cut to the same text")
	}
	fi, err := os.Stat(filepath.Join(stateDir, "rejected.log"))
	if err != nil || fi.Size() > logLimit {
		t.Errorf("rejected.log = %v, %v, want at most %d bytes", fi, err, logLimit)
	}
}

func TestEachLogIsCappedWithOneRotatedGeneration(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	hookLog := filepath.Join(stateDir, "hook.log")
	rejLog := filepath.Join(stateDir, "rejected.log")

	// Each message is about 1 KiB, so 700 of them fill the log more than twice
	// over and the first generation is rotated out entirely.
	pad := strings.Repeat("p", 1000)
	const messages = 700
	for i := range messages {
		if err := s.LogHook(fmt.Sprintf("m%04d %s", i, pad)); err != nil {
			t.Fatalf("LogHook %d: %v", i, err)
		}
	}
	reason := strings.Repeat("r", 4000)
	for i := range 3 {
		b := onePending(t, s, file, idRange(i*100, i*100+100)...)
		var rejected []usagestate.Rejected
		for _, k := range b.Keys {
			rejected = append(rejected, usagestate.Rejected{SessionID: "sess-1", MessageID: k.MessageID, Reason: reason})
		}
		if err := s.AckRejected(b, rejected); err != nil {
			t.Fatalf("AckRejected %d: %v", i, err)
		}
	}

	for _, path := range []string{hookLog, rejLog} {
		for _, p := range []string{path, path + ".1"} {
			fi, err := os.Stat(p)
			if err != nil {
				t.Fatalf("stat %s: %v", p, err)
			}
			if fi.Size() > logLimit {
				t.Errorf("%s holds %d bytes, want at most %d", p, fi.Size(), logLimit)
			}
		}
		assertAbsent(t, path+".2")
	}

	current := logLines(t, hookLog)
	rotated := logLines(t, hookLog+".1")
	last := current[len(current)-1]
	if !strings.Contains(last, fmt.Sprintf(" m%04d ", messages-1)) {
		t.Errorf("hook.log ends with %.40q, want the last message", last)
	}
	if strings.Contains(rotated[0], " m0000 ") {
		t.Error("the first message survived two rotations")
	}
	// The rotated generation runs straight on into the current one.
	var lastRotated, firstCurrent int
	if _, err := fmt.Sscanf(strings.SplitN(rotated[len(rotated)-1], " ", 2)[1], "m%04d", &lastRotated); err != nil {
		t.Fatalf("parse %q: %v", rotated[len(rotated)-1], err)
	}
	if _, err := fmt.Sscanf(strings.SplitN(current[0], " ", 2)[1], "m%04d", &firstCurrent); err != nil {
		t.Fatalf("parse %q: %v", current[0], err)
	}
	if firstCurrent != lastRotated+1 {
		t.Errorf("hook.log.1 ends at m%04d and hook.log starts at m%04d, want no gap", lastRotated, firstCurrent)
	}
	assertNoLeftovers(t, stateDir)
}

func TestConcurrentLogHookCallsKeepEveryLineWhole(t *testing.T) {
	s, stateDir, _ := newStore(t)
	const workers, each = 8, 50
	var wg sync.WaitGroup
	errs := make(chan error, workers*each)
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range each {
				if err := s.LogHook(fmt.Sprintf("w%d-%03d %s", w, i, strings.Repeat("x", 200))); err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	seen := map[string]bool{}
	for _, l := range logLines(t, filepath.Join(stateDir, "hook.log")) {
		parts := strings.Split(l, " ")
		if len(parts) != 3 || len(parts[2]) != 200 {
			t.Fatalf("hook.log line %.60q is not whole", l)
		}
		seen[parts[1]] = true
	}
	if len(seen) != workers*each {
		t.Errorf("hook.log holds %d distinct messages, want %d", len(seen), workers*each)
	}
}
