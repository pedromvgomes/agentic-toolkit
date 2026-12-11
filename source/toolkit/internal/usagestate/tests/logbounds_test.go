//go:build unix

package tests

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"syscall"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// ackOne logs one rejected row with the given reason and identifiers and
// returns the one line it wrote.
func ackOne(t *testing.T, r usagestate.Rejected) rejectedLine {
	t.Helper()
	s, stateDir, tdir := newStore(t)
	b := onePending(t, s, transcript(t, tdir, "a.jsonl"), "msg_1")
	if err := s.AckRejected(b, []usagestate.Rejected{r}); err != nil {
		t.Fatalf("AckRejected: %v", err)
	}
	got := rejectedLog(t, stateDir)
	if len(got) != 1 {
		t.Fatalf("rejected.log = %+v, want 1 line", got)
	}
	return got[0]
}

func TestARejectReasonOfExactlyTheBoundIsKeptWhole(t *testing.T) {
	reason := strings.Repeat("r", 4096)
	if got := ackOne(t, usagestate.Rejected{SessionID: "s", MessageID: "m", Reason: reason}).Reason; got != reason {
		t.Errorf("a reason of 4096 bytes was logged as %d bytes, want it kept whole", len(got))
	}
}

func TestARejectReasonIsCutBeforeARuneItWouldSplit(t *testing.T) {
	reason := strings.Repeat("a", 4095) + strings.Repeat("é", 3)
	want := strings.Repeat("a", 4095)
	if got := ackOne(t, usagestate.Rejected{SessionID: "s", MessageID: "m", Reason: reason}).Reason; got != want {
		t.Errorf("reason = %d bytes, want the 4095 bytes before the split rune", len(got))
	}
}

func TestARejectReasonWithNoRuneStartInItsBoundIsCutToNothing(t *testing.T) {
	reason := strings.Repeat("\x80", 5000)
	if got := ackOne(t, usagestate.Rejected{SessionID: "s", MessageID: "m", Reason: reason}).Reason; got != "" {
		t.Errorf("reason = %q, want it cut to nothing", got)
	}
}

func TestARejectIdentifierOfExactlyTheBoundIsKeptWhole(t *testing.T) {
	id := strings.Repeat("i", 256)
	got := ackOne(t, usagestate.Rejected{SessionID: id, MessageID: id, Reason: "r"})
	if got.SessionID != id || got.MessageID != id {
		t.Errorf("identifiers of 256 bytes were logged as %d and %d bytes, want them kept whole", len(got.SessionID), len(got.MessageID))
	}
}

func TestARejectIdentifierIsCutBeforeARuneItWouldSplit(t *testing.T) {
	// The prefix budget is 256 minus the 17-byte suffix, so the é spans bytes
	// 238 and 239 and the cut falls before it.
	id := strings.Repeat("a", 238) + "é" + strings.Repeat("b", 100)
	sum := sha256.Sum256([]byte(id))
	want := strings.Repeat("a", 238) + "~" + hex.EncodeToString(sum[:8])
	if got := ackOne(t, usagestate.Rejected{SessionID: id, MessageID: id, Reason: "r"}).SessionID; got != want {
		t.Errorf("identifier = %q, want %q", got, want)
	}
}

func TestARejectIdentifierWithNoRuneStartInItsBoundKeepsOnlyItsHash(t *testing.T) {
	id := strings.Repeat("\x80", 300)
	sum := sha256.Sum256([]byte(id))
	want := "~" + hex.EncodeToString(sum[:8])
	if got := ackOne(t, usagestate.Rejected{SessionID: id, MessageID: id, Reason: "r"}).SessionID; got != want {
		t.Errorf("identifier = %q, want %q", got, want)
	}
}

// descriptorsOf lists the descriptors this process holds on the file at path,
// found by the file's identity.
func descriptorsOf(path string) []int {
	var want syscall.Stat_t
	if err := syscall.Stat(path, &want); err != nil {
		return nil
	}
	var fds []int
	for fd := 3; fd < 1024; fd++ {
		var got syscall.Stat_t
		if err := syscall.Fstat(fd, &got); err != nil {
			continue
		}
		if got.Dev == want.Dev && got.Ino == want.Ino {
			fds = append(fds, fd)
		}
	}
	return fds
}

// closeWhenOpened starts a goroutine that closes every descriptor the process
// opens on the file at path, as soon as one exists, and then stops. The
// returned function stops it and waits for it.
func closeWhenOpened(path string) (stop func()) {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for {
			select {
			case <-done:
				return
			default:
			}
			if fds := descriptorsOf(path); len(fds) > 0 {
				for _, fd := range fds {
					_ = syscall.Close(fd)
				}
				return
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

// manyRejected is enough rows that appending them keeps the log and its lock
// open for far longer than a scan of the descriptor table takes.
func manyRejected() []usagestate.Rejected {
	out := make([]usagestate.Rejected, 20_000)
	for i := range out {
		out[i] = usagestate.Rejected{SessionID: "sess-1", MessageID: fmt.Sprintf("msg_%05d", i), Reason: "bad"}
	}
	return out
}

// ackWhileClosing acks a fresh batch with manyRejected while a goroutine closes
// the descriptor the process opens on stateDir/closing, and returns the
// error.
func ackWhileClosing(t *testing.T, s *usagestate.Store, stateDir, tdir, closing string, attempt int) error {
	t.Helper()
	file := transcript(t, tdir, fmt.Sprintf("t%d.jsonl", attempt))
	mustStage(t, s, file, rows(fmt.Sprintf("msg_a%d", attempt)))
	bs := mustPending(t, s)
	b := bs[len(bs)-1]
	stop := closeWhenOpened(stateDir + "/" + closing)
	defer stop()
	return s.AckRejected(b, manyRejected())
}

func TestAppendingToALogReturnsTheErrorOfReleasingTheLogLock(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	var last error
	for attempt := range 40 {
		last = ackWhileClosing(t, s, stateDir, tdir, "log.lock", attempt)
		if last != nil && strings.Contains(last.Error(), "release log lock") {
			return
		}
	}
	t.Errorf("AckRejected with its log lock closed under it = %v, want the release log lock error", last)
}

func TestAppendingToALogKeepsTheWriteErrorWhenClosingTheLogAlsoFails(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	var last error
	for attempt := range 40 {
		last = ackWhileClosing(t, s, stateDir, tdir, "rejected.log", attempt)
		if last != nil && strings.Contains(last.Error(), "usagestate: write") {
			return
		}
	}
	t.Errorf("AckRejected with its log closed under it = %v, want the write error", last)
}

func TestAppendingToALogLeavesNoDescriptorOnIt(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	b := onePending(t, s, transcript(t, tdir, "a.jsonl"), "msg_1")
	if err := s.AckRejected(b, []usagestate.Rejected{{SessionID: "s", MessageID: "m", Reason: "bad"}}); err != nil {
		t.Fatalf("AckRejected: %v", err)
	}
	if err := s.LogHook("x"); err != nil {
		t.Fatalf("LogHook: %v", err)
	}
	for _, name := range []string{"rejected.log", "hook.log", "log.lock"} {
		if fds := descriptorsOf(stateDir + "/" + name); len(fds) != 0 {
			t.Errorf("%s is still open on descriptors %v after the append returned", name, fds)
		}
	}
}
