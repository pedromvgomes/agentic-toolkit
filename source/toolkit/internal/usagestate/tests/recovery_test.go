//go:build unix

package tests

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

func TestCorruptBatchIsQuarantinedAndPendingContinues(t *testing.T) {
	s, stateDir := newStore(t)
	mustStage(t, s, rows("req_1"))

	outbox := filepath.Join(stateDir, "outbox")
	corrupt := filepath.Join(outbox, "00000099.json")
	if err := os.WriteFile(corrupt, []byte("garbage"), 0o600); err != nil {
		t.Fatalf("write batch: %v", err)
	}

	bs := mustPending(t, s)
	if len(bs) != 1 || !reflect.DeepEqual(pendingIDs(t, bs), []string{"req_1"}) {
		t.Errorf("Pending beside a corrupt batch = %+v, want only the sound batch", bs)
	}
	if _, err := os.Stat(corrupt); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the corrupt batch is still under its batch name: %v", err)
	}
	st := mustStats(t, s)
	if len(st.Quarantined) != 1 || !strings.HasPrefix(st.Quarantined[0], corrupt+".corrupt-") {
		t.Fatalf("Stats.Quarantined = %v, want the corrupt batch", st.Quarantined)
	}
	if raw, err := os.ReadFile(st.Quarantined[0]); err != nil || string(raw) != "garbage" {
		t.Errorf("quarantined batch = %q, %v; want the corrupt bytes kept", raw, err)
	}
	if st.PendingBatches != 1 || st.PendingRows != 1 {
		t.Errorf("Stats = %+v, want 1 batch of 1 row pending", st)
	}

	res := mustStage(t, s, rows("req_1", "req_2"))
	if res.Staged != 1 {
		t.Errorf("Stage after the quarantine = %+v, want only req_2 staged", res)
	}
}

func TestCorruptBatchFoundByStageIsQuarantinedAndReported(t *testing.T) {
	s, stateDir := newStore(t)
	outbox := filepath.Join(stateDir, "outbox")
	if err := os.MkdirAll(outbox, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	corrupt := filepath.Join(outbox, "00000001.json")
	// Rows that are not a list make a batch unreadable even though it is
	// valid JSON.
	if err := os.WriteFile(corrupt, []byte(`{"version":2,"id":"ab","rows":"m"}`), 0o600); err != nil {
		t.Fatalf("write batch: %v", err)
	}

	res := mustStage(t, s, rows("req_1"))
	if res.Staged != 1 {
		t.Errorf("Stage beside a corrupt batch = %+v, want 1 staged", res)
	}
	if len(res.Quarantined) != 1 || !strings.HasPrefix(res.Quarantined[0], corrupt+".corrupt-") {
		t.Errorf("Quarantined = %v, want the corrupt batch", res.Quarantined)
	}
	if got := pendingIDs(t, mustPending(t, s)); !reflect.DeepEqual(got, []string{"req_1"}) {
		t.Errorf("pending = %v, want [req_1]", got)
	}
}

func TestABatchOfTheEarlierVersionIsQuarantined(t *testing.T) {
	s, stateDir := newStore(t)
	old := `{"version":1,"id":"ab","keys":[{"file":"/t/a.jsonl","message_id":"msg_1"}],"rows":[{"session_id":"sess-1","message_id":"msg_1"}]}` + "\n"
	path := filepath.Join(stateDir, "outbox", "00000001.json")
	writeFile(t, path, old)

	res := mustStage(t, s, rows("req_1"))
	if res.Staged != 1 || len(res.Quarantined) != 1 || !strings.HasPrefix(res.Quarantined[0], path+".corrupt-") {
		t.Fatalf("Stage = %+v, want req_1 staged and the old batch moved aside", res)
	}
	if raw, err := os.ReadFile(res.Quarantined[0]); err != nil || string(raw) != old {
		t.Errorf("quarantined batch = %q, %v; want the old bytes kept", raw, err)
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s)), []string{"req_1"})
}

// batchSize is the serialised size of a batch holding a row per id. Rows
// with ids of one length make batches of one size.
func batchSize(t *testing.T, ids ...string) int64 {
	t.Helper()
	s, _ := newStore(t)
	return onePending(t, s, ids...).Bytes
}

func TestABoundOfZeroHoldsNothing(t *testing.T) {
	big, stateDir := newStore(t)
	mustStage(t, big, rows("req_held"))
	s, err := usagestate.Open(stateDir, 0)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	res := mustStage(t, s, rows("req_1", "req_2", "req_1"))
	if res.NotHeld != 3 || res.Staged != 0 || res.Batch != 0 || res.Dropped != 0 {
		t.Errorf("Stage at a bound of 0 = %+v, want every row not held and nothing written", res)
	}
	// A batch held under an earlier bound is left for a flusher to send.
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s)), []string{"req_held"})

	fresh, freshDir := newStoreBound(t, 0)
	if res := mustStage(t, fresh, rows("req_1")); res.NotHeld != 1 {
		t.Errorf("Stage at a bound of 0 = %+v, want the row not held", res)
	}
	assertAbsent(t, filepath.Join(freshDir, "outbox"))
}

func TestOpenRefusesANegativeBound(t *testing.T) {
	if _, err := usagestate.Open(filepath.Join(t.TempDir(), "state"), -1); err == nil {
		t.Error("Open with a bound of -1 returned no error")
	}
}

func TestAFullOutboxDropsItsOldestBatchAndCountsItsRows(t *testing.T) {
	size := batchSize(t, idRange(0, 4)...)
	s, _ := newStoreBound(t, size*5/2)
	oldest := onePending(t, s, idRange(0, 4)...)
	mustStage(t, s, rows(idRange(4, 8)...))

	res := mustStage(t, s, rows(idRange(8, 12)...))
	if res.Staged != 4 || res.Dropped != 4 {
		t.Fatalf("Stage into a full Outbox = %+v, want 4 staged and the oldest batch's 4 rows dropped", res)
	}
	bs := mustPending(t, s)
	assertExactlyOnce(t, "pending", pendingIDs(t, bs), idRange(4, 12))
	for _, b := range bs {
		if b.ID == oldest.ID {
			t.Errorf("the oldest batch %d is still pending", oldest.Number)
		}
	}
	if st := mustStats(t, s); st.PendingBytes > size*5/2 {
		t.Errorf("the Outbox holds %d bytes, want at most %d", st.PendingBytes, size*5/2)
	}
}

func TestABoundLoweredBelowWhatIsHeldDropsUntilTheNewBatchFits(t *testing.T) {
	size := batchSize(t, idRange(0, 4)...)
	big, stateDir := newStore(t)
	for i := range 3 {
		mustStage(t, big, rows(idRange(i*4, i*4+4)...))
	}
	bound := size * 6 / 5
	s, err := usagestate.Open(stateDir, bound)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	res := mustStage(t, s, rows(idRange(12, 16)...))
	if res.Staged != 4 || res.Dropped != 12 {
		t.Fatalf("Stage under a lowered bound = %+v, want 4 staged and all 12 held rows dropped", res)
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s)), idRange(12, 16))
	if st := mustStats(t, s); st.PendingBytes > bound {
		t.Errorf("the Outbox holds %d bytes, want at most %d", st.PendingBytes, bound)
	}
}

func TestRowsThatDoNotFitTheBoundTogetherKeepTheNewest(t *testing.T) {
	two := batchSize(t, idRange(0, 2)...)
	three := batchSize(t, idRange(0, 3)...)
	s, _ := newStoreBound(t, (two+three)/2)

	res := mustStage(t, s, rows(idRange(0, 4)...))
	if res.Staged != 2 || res.Dropped != 2 || res.Rejected != 0 {
		t.Fatalf("Stage = %+v, want the newest 2 staged and the oldest 2 dropped", res)
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s)), idRange(2, 4))
}

func TestARowGivenAgainWhoseBatchIsDisplacedIsStagedInTheNewBatch(t *testing.T) {
	one := batchSize(t, "req_A")
	two := batchSize(t, "req_A", "req_C")
	s, _ := newStoreBound(t, one+two)
	mustStage(t, s, rows("req_A"))
	mustStage(t, s, rows("req_B"))

	res := mustStage(t, s, rows("req_A", "req_C"))
	if res.Staged != 2 || res.Skipped != 0 || res.Dropped != 0 {
		t.Fatalf("Stage = %+v, want req_A and req_C staged, nothing skipped or dropped", res)
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s)), []string{"req_A", "req_B", "req_C"})
	if st := mustStats(t, s); st.PendingBytes > one+two {
		t.Errorf("the Outbox holds %d bytes, want at most %d", st.PendingBytes, one+two)
	}
}

// interruptedReadmit leaves req_A in two batches, [req_A] and [req_A, req_C],
// beside [req_B], as a Stage interrupted between writing its batch and
// deleting the one it displaced does. It returns a Store over that state that
// is not interrupted.
func interruptedReadmit(t *testing.T) *usagestate.Store {
	t.Helper()
	one := batchSize(t, "req_A")
	two := batchSize(t, "req_A", "req_C")
	s, stateDir := newStoreBound(t, one+two)
	mustStage(t, s, rows("req_A"))
	mustStage(t, s, rows("req_B"))

	failing, err := usagestate.OpenWith(stateDir, one+two, usagestate.Hooks{
		AfterBatchWrite: func() error { return errors.New("interrupted") },
	})
	if err != nil {
		t.Fatalf("OpenWith: %v", err)
	}
	if _, err := failing.Stage(rows("req_A", "req_C")); err == nil {
		t.Fatal("Stage succeeded past a failing AfterBatchWrite")
	}
	if got := pendingIDs(t, mustPending(t, s)); !reflect.DeepEqual(got, []string{"req_A", "req_A", "req_B", "req_C"}) {
		t.Fatalf("pending = %v, want req_A in two batches beside req_B and req_C", got)
	}
	return s
}

func TestARowInTwoBatchesIsCountedOnceAndNotDroppedWithItsOlderCopy(t *testing.T) {
	s := interruptedReadmit(t)
	if st := mustStats(t, s); st.PendingRows != 3 {
		t.Errorf("Stats.PendingRows = %d, want 3: req_A counted once", st.PendingRows)
	}

	// [req_D] displaces [req_A] and [req_B]; req_A survives in [req_A, req_C].
	res := mustStage(t, s, rows("req_D"))
	if res.Staged != 1 || res.Dropped != 1 {
		t.Fatalf("Stage = %+v, want req_D staged and only req_B dropped", res)
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s)), []string{"req_A", "req_C", "req_D"})

	res = mustStage(t, s, rows("req_A"))
	if res.Batch != 0 || res.Staged != 0 || res.Skipped != 1 {
		t.Errorf("Stage = %+v, want req_A skipped as already pending", res)
	}
}

func TestARowGivenAgainWhoseOlderCopyIsDisplacedIsNotStagedAgain(t *testing.T) {
	s := interruptedReadmit(t)

	// req_A survives in [req_A, req_C] when [req_A] is displaced to make room
	// for req_D, so it is still pending.
	res := mustStage(t, s, rows("req_A", "req_D"))
	if res.Staged != 1 || res.Skipped != 1 || res.Dropped != 1 {
		t.Fatalf("Stage = %+v, want req_D staged, req_A skipped and req_B dropped", res)
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s)), []string{"req_A", "req_C", "req_D"})
}

func TestARowReadmittedFromADisplacedBatchCanDisplaceTheNextOne(t *testing.T) {
	one := batchSize(t, "req_A")
	s, _ := newStoreBound(t, 2*one)
	mustStage(t, s, rows("req_A"))
	mustStage(t, s, rows("req_B"))

	// [req_C] alone displaces only req_A's batch; [req_A, req_C] then no
	// longer fits beside req_B's.
	res := mustStage(t, s, rows("req_A", "req_C"))
	if res.Staged != 2 || res.Skipped != 0 || res.Dropped != 1 {
		t.Fatalf("Stage = %+v, want req_A and req_C staged and req_B dropped", res)
	}
	bs := mustPending(t, s)
	if len(bs) != 1 {
		t.Fatalf("pending = %d batches, want only the new one", len(bs))
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, bs), []string{"req_A", "req_C"})
}

func TestARowLargerThanTheBoundIsRejectedAndTheOthersStaged(t *testing.T) {
	bound := batchSize(t, idRange(0, 4)...)
	s, stateDir := newStoreBound(t, bound)
	huge := row("req_0000")
	huge.Model += strings.Repeat("x", int(bound))
	in := []usagerow.Row{huge, row("req_0001"), row("req_0002")}

	res := mustStage(t, s, in)
	if res.Staged != 2 || res.Rejected != 1 || res.Dropped != 0 || res.Batch == 0 {
		t.Fatalf("Stage = %+v, want 2 staged and 1 rejected", res)
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s)), []string{"req_0001", "req_0002"})
	got := rejectedLog(t, stateDir)
	if len(got) != 1 || got[0].RequestID != "req_0000" || got[0].Reason != usagestate.ReasonOversize || got[0].Batch != "" {
		t.Fatalf("rejected.log = %+v, want req_0000 rejected as oversize under no batch", got)
	}

	// Nothing records the rejected row, so it is rejected again when given again.
	res = mustStage(t, s, in)
	if res.Staged != 0 || res.Rejected != 1 || res.Skipped != 2 {
		t.Errorf("restage = %+v, want the pending rows skipped and the oversize row rejected again", res)
	}
}

func TestAFlusherAcknowledgingADroppedBatchChangesNothing(t *testing.T) {
	size := batchSize(t, idRange(0, 4)...)
	s, stateDir := newStoreBound(t, size*3/2)
	mustStage(t, s, rows(idRange(0, 4)...))
	read := mustPending(t, s)
	if len(read) != 1 {
		t.Fatalf("pending = %d batches, want 1", len(read))
	}
	dropped := read[0]

	// A Stage drops the batch while the flusher is sending its copy.
	if res := mustStage(t, s, rows(idRange(4, 8)...)); res.Dropped != 4 {
		t.Fatalf("Stage = %+v, want the flusher's batch dropped", res)
	}
	later := mustPending(t, s)

	if _, ok, err := s.Bind(dropped, "sha256:aa"); err != nil || ok {
		t.Errorf("Bind of the dropped batch = %v, %v; want not bound and no error", ok, err)
	}
	if gone, err := s.AckRejected(dropped, []usagestate.Rejected{{RequestID: "req_0000", Reason: "bad"}}); err != nil || gone != 4 {
		t.Errorf("AckRejected of the dropped batch = %d, %v; want its 4 rows gone and no error", gone, err)
	}
	if err := s.Ack(dropped); err != nil {
		t.Errorf("Ack of the dropped batch: %v", err)
	}
	if got := mustPending(t, s); !reflect.DeepEqual(got, later) {
		t.Errorf("pending after acknowledging the dropped batch = %+v, want %+v unchanged", got, later)
	}
	assertAbsent(t, filepath.Join(stateDir, "rejected.log"))
}

func TestAcknowledgingABatchReportsGoneOnlyTheRowsNoBatchHolds(t *testing.T) {
	s, _ := newStore(t)
	mustStage(t, s, rows("req_1", "req_2"))
	b := mustPending(t, s)[0]
	if gone, err := s.AckRejected(b, nil); err != nil || gone != 0 {
		t.Fatalf("AckRejected of a present batch = %d, %v; want 0 gone", gone, err)
	}
	mustStage(t, s, rows("req_2"))
	if gone, err := s.AckRejected(b, nil); err != nil || gone != 1 {
		t.Errorf("AckRejected of a gone batch = %d, %v; want req_1 gone and req_2 held by a later batch", gone, err)
	}
}

func TestStatsReportsAStateDirectoryItCannotList(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory whatever its mode")
	}
	s, stateDir := newStore(t)
	mustStage(t, s, rows("req_1"))

	// Search permission without read: every file in the directory opens, but
	// the directory itself cannot be listed.
	if err := os.Chmod(stateDir, 0o300); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(stateDir, 0o700) })

	if _, err := s.Stats(); err == nil {
		t.Error("Stats over an unlistable state directory returned no error")
	}
}
