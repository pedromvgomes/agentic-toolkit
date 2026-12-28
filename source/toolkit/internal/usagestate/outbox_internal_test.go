//go:build unix

package usagestate

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
)

// readsOf returns a function giving the batch files s has read since it was
// last called, in order.
func readsOf(s *Store) func() []string {
	var reads []string
	s.cache.onRead = func(name string) { reads = append(reads, name) }
	return func() []string {
		out := reads
		reads = nil
		return out
	}
}

func openTest(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func stageID(t *testing.T, s *Store, id string) StageResult {
	t.Helper()
	res, err := s.Stage([]usagerow.Row{testRow(id)})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func wantReads(t *testing.T, got []string, numbers ...int) {
	t.Helper()
	var want []string
	for _, n := range numbers {
		want = append(want, batchFileName(n))
	}
	if !slices.Equal(got, want) {
		t.Errorf("read %v, want %v", got, want)
	}
}

func TestStageReadsOnlyBatchFilesThatAreNew(t *testing.T) {
	s := openTest(t, t.TempDir())
	reads := readsOf(s)
	bound := s.WithDestination("dest")
	stageID(t, s, "a")
	wantReads(t, reads())
	stageID(t, bound, "b")
	wantReads(t, reads(), 1)
	stageID(t, s, "c")
	wantReads(t, reads(), 2)
	if res := stageID(t, bound, "a"); res.Skipped != 1 || res.Staged != 0 {
		t.Errorf("result %+v, want the row held by an unread batch skipped", res)
	}
	wantReads(t, reads(), 3)
}

func TestPendingReturnsRowsOfBatchesAlreadyCached(t *testing.T) {
	s := openTest(t, t.TempDir())
	stageID(t, s, "a")
	if _, err := s.Stats(); err != nil {
		t.Fatal(err)
	}
	bs, err := s.Pending()
	if err != nil || len(bs) != 1 || len(bs[0].Rows) != 1 {
		t.Fatalf("Pending = %+v, %v; want one batch with its row", bs, err)
	}
}

func TestPendingHereReadsAnUnchangedBatchOfAnotherDestinationOnce(t *testing.T) {
	dir := t.TempDir()
	staging := openTest(t, dir)
	stageID(t, staging.WithDestination("other"), "a")
	stageID(t, staging, "b")
	stageID(t, staging.WithDestination("here"), "c")

	s := openTest(t, dir).WithDestination("here")
	reads := readsOf(s)
	wantHere := func() {
		t.Helper()
		bs, err := s.PendingHere()
		if err != nil || len(bs) != 1 || bs[0].Number != 3 || len(bs[0].Rows) != 1 || bs[0].Rows[0].RequestID != "c" {
			t.Fatalf("PendingHere = %+v, %v; want batch 3 with its row", bs, err)
		}
	}
	wantHere()
	wantReads(t, reads(), 1, 2, 3)
	wantHere()
	wantReads(t, reads(), 3)

	if st, err := s.Stats(); err != nil || st.PendingBatches != 3 || st.PendingRows != 3 {
		t.Errorf("Stats = %+v, %v; want all three batches counted", st, err)
	}
	if res := stageID(t, s, "a"); res.Skipped != 1 {
		t.Errorf("result %+v, want the row held by the unread batch skipped", res)
	}
	wantReads(t, reads())

	// A batch bound to this destination since the last scan is read again.
	bs, err := s.Pending()
	if err != nil || len(bs) != 3 || len(bs[0].Rows) != 1 {
		t.Fatalf("Pending = %+v, %v; want every batch with its rows", bs, err)
	}
	if _, ok, err := s.Bind(bs[0], "here"); err != nil || !ok {
		t.Fatalf("Bind = %v, %v", ok, err)
	}
	reads()
	if bs, err := s.PendingHere(); err != nil || len(bs) != 2 || len(bs[0].Rows) != 1 {
		t.Errorf("PendingHere = %+v, %v; want the rebound batch with its row too", bs, err)
	}
	wantReads(t, reads(), 1, 3)
}

func TestRecordFlushIfDrainedReadsAnUnchangedBatchOnce(t *testing.T) {
	dir := t.TempDir()
	stageID(t, openTest(t, dir).WithDestination("other"), "a")

	s := openTest(t, dir).WithDestination("here")
	reads := readsOf(s)
	record := func() {
		t.Helper()
		if drained, err := s.RecordFlushIfDrained(time.Now()); err != nil || !drained {
			t.Fatalf("RecordFlushIfDrained = %v, %v; want true", drained, err)
		}
	}
	record()
	wantReads(t, reads(), 1)
	record()
	wantReads(t, reads())
}

func TestABatchFileReplacedByAnotherProcessIsReadAgain(t *testing.T) {
	dir := t.TempDir()
	s := openTest(t, dir)
	stageID(t, s, "a")
	stageID(t, s, "b")
	if _, err := s.Stats(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(outboxDir(dir), batchFileName(1))
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := marshalBatch(mustBatchID(t), "", []usagerow.Row{testRow("z")})
	if err != nil {
		t.Fatal(err)
	}
	if err := writeBatch(dir, 1, raw); err != nil {
		t.Fatal(err)
	}
	// Same name, size and modification time: only the inode tells them apart.
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	if int64(len(raw)) != before.Size() {
		t.Fatalf("replacement is %d bytes, want %d", len(raw), before.Size())
	}

	reads := readsOf(s)
	if res := stageID(t, s, "z"); res.Skipped != 1 {
		t.Errorf("result %+v, want the replacement's row pending", res)
	}
	wantReads(t, reads(), 1)
	if res := stageID(t, s, "a"); res.Staged != 1 {
		t.Errorf("result %+v, want the replaced batch's row staged", res)
	}
}

func TestABatchFileRewrittenInPlaceIsReadAgain(t *testing.T) {
	dir := t.TempDir()
	s := openTest(t, dir)
	stageID(t, s, "a")
	if _, err := s.Stats(); err != nil {
		t.Fatal(err)
	}
	raw, err := marshalBatch(mustBatchID(t), "", []usagerow.Row{testRow("y"), testRow("z")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outboxDir(dir), batchFileName(1)), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if res := stageID(t, s, "z"); res.Skipped != 1 {
		t.Errorf("result %+v, want the rewritten batch's row pending", res)
	}
}

func TestADeletedBatchFileLeavesTheCache(t *testing.T) {
	dir := t.TempDir()
	s := openTest(t, dir)
	stageID(t, s, "a")
	stageID(t, s, "b")
	if _, err := s.Stats(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(outboxDir(dir), batchFileName(1))); err != nil {
		t.Fatal(err)
	}
	if res := stageID(t, s, "a"); res.Staged != 1 {
		t.Errorf("result %+v, want the deleted batch's row staged", res)
	}
	if files := s.cache.load(); len(files) != 1 || files[batchFileName(2)].info == nil {
		t.Errorf("cache holds %d files, want only batch 2", len(files))
	}
}
