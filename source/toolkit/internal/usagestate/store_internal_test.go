//go:build unix

package usagestate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
)

func testRow(id string) usagerow.Row {
	return usagerow.Row{RequestID: id, Harness: usagerow.Harness, SessionID: "sess-1", Model: "m", MonitoringEnvironment: "LOCAL"}
}

func notRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
}

// readOnlyDir makes dir read-only for the rest of the test.
func readOnlyDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

// rowOfBatchSize returns a row whose batch, under id, alone serialises to
// exactly size bytes.
func rowOfBatchSize(t *testing.T, id string, size int) usagerow.Row {
	t.Helper()
	r := testRow("m1")
	base, err := marshalBatch(id, "", []usagerow.Row{r})
	if err != nil {
		t.Fatal(err)
	}
	r.Model += strings.Repeat("x", size-len(base))
	raw, err := marshalBatch(id, "", []usagerow.Row{r})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != size {
		t.Fatalf("batch is %d bytes, want %d", len(raw), size)
	}
	return r
}

func mustBatchID(t *testing.T) string {
	t.Helper()
	id, err := newBatchID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestARowWhoseBatchAloneFillsTheBoundExactlyIsStaged(t *testing.T) {
	const bound = 4096
	s, err := Open(t.TempDir(), bound)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Stage([]usagerow.Row{rowOfBatchSize(t, mustBatchID(t), bound)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Staged != 1 || res.Rejected != 0 || res.Dropped != 0 {
		t.Errorf("result %+v, want the row staged", res)
	}
}

func TestARowWhoseBatchAloneExceedsTheBoundByOneByteIsRejected(t *testing.T) {
	const bound = 4096
	s, err := Open(t.TempDir(), bound)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Stage([]usagerow.Row{rowOfBatchSize(t, mustBatchID(t), bound+1)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Staged != 0 || res.Rejected != 1 || res.Batch != 0 {
		t.Errorf("result %+v, want the row rejected and no batch", res)
	}
}

func TestFitNewestKeepsEveryRowWhenTheyFitTogether(t *testing.T) {
	rows := []usagerow.Row{testRow("a"), testRow("b"), testRow("c")}
	raw, err := marshalBatch("id", "", rows)
	if err != nil {
		t.Fatal(err)
	}
	n, got, err := fitNewest("id", "", rows, int64(len(raw)))
	if err != nil || n != 3 || string(got) != string(raw) {
		t.Errorf("fitNewest = %d, %v; want all 3 rows", n, err)
	}
	one, err := marshalBatch("id", "", rows[2:])
	if err != nil {
		t.Fatal(err)
	}
	n, got, err = fitNewest("id", "", rows, int64(len(one)))
	if err != nil || n != 1 || string(got) != string(one) {
		t.Errorf("fitNewest at one row's size = %d, %v; want the newest row alone", n, err)
	}
}

// unlockableStore returns a Store whose directory cannot take the lock file.
func unlockableStore(t *testing.T) *Store {
	t.Helper()
	notRoot(t)
	dir := t.TempDir()
	readOnlyDir(t, dir)
	return &Store{dir: dir, turn: make(chan struct{}, 1)}
}

func TestBindReportsNotBoundWhenTheLockCannotBeTaken(t *testing.T) {
	b := Batch{Number: 1, ID: "id"}
	out, ok, err := unlockableStore(t).Bind(b, "dest")
	if err == nil {
		t.Fatal("Bind returned no error")
	}
	if ok || out.Number != 1 || out.Destination != "" {
		t.Errorf("Bind = (%+v, %v), want the batch unchanged and not bound", out, ok)
	}
}

func TestBindReportsNotBoundWhenTheBatchFileCannotBeRead(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(outboxDir(dir), batchFileName(1)), 0o700); err != nil {
		t.Fatal(err)
	}
	_, ok, err := s.Bind(Batch{Number: 1, ID: "id"}, "dest")
	if err == nil {
		t.Fatal("Bind returned no error")
	}
	if ok {
		t.Error("Bind reported the batch bound beside the error")
	}
}

func TestBindReportsNotBoundWhenTheReboundBatchCannotBeWritten(t *testing.T) {
	notRoot(t)
	dir := t.TempDir()
	s, err := Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Stage([]usagerow.Row{testRow("m1")}); err != nil {
		t.Fatal(err)
	}
	bs, err := s.Pending()
	if err != nil || len(bs) != 1 {
		t.Fatalf("Pending = %v, %v", bs, err)
	}
	readOnlyDir(t, outboxDir(dir))
	_, ok, err := s.Bind(bs[0], "dest")
	if err == nil {
		t.Fatal("Bind returned no error")
	}
	if ok {
		t.Error("Bind reported the batch bound beside the error")
	}
}

func TestFitBatchLeavesNothingOutWhenTheWholeBatchFits(t *testing.T) {
	rows := []usagerow.Row{testRow("a"), testRow("b")}
	raw, err := marshalBatch("id", "", rows)
	if err != nil {
		t.Fatal(err)
	}
	kept, oversize, got, left, err := fitBatch("id", "", rows, int64(len(raw)))
	if err != nil || len(kept) != 2 || len(oversize) != 0 || left != 0 || string(got) != string(raw) {
		t.Errorf("fitBatch = %d kept, %d oversize, left %d, %v; want both rows kept and none left out", len(kept), len(oversize), left, err)
	}
}

func TestFitBatchHoldsARowWhoseBatchAloneFillsTheRoomExactly(t *testing.T) {
	const room = 4096
	exact := rowOfBatchSize(t, "id", room)
	rows := []usagerow.Row{testRow("b"), exact}
	kept, oversize, raw, left, err := fitBatch("id", "", rows, room)
	if err != nil {
		t.Fatal(err)
	}
	if len(oversize) != 0 {
		t.Errorf("oversize = %d rows, want the row that fills the room held", len(oversize))
	}
	if len(kept) != 1 || kept[0].RequestID != exact.RequestID || left != 1 || int64(len(raw)) != room {
		t.Errorf("fitBatch kept %d, left %d, %d bytes; want the exact row kept, one left out, %d bytes", len(kept), left, len(raw), room)
	}
}

func TestFitBatchReportsEveryRowOversizeWithNoneLeftOut(t *testing.T) {
	rows := []usagerow.Row{testRow("a"), testRow("b")}
	kept, oversize, raw, left, err := fitBatch("id", "", rows, 10)
	if err != nil || len(kept) != 0 || len(oversize) != 2 || raw != nil || left != 0 {
		t.Errorf("fitBatch = %d kept, %d oversize, left %d, %v; want every row oversize and none left out", len(kept), len(oversize), left, err)
	}
}

// unmarshalable is a row encoding/json refuses: a year past 9999 has no RFC 3339 form.
func unmarshalable() usagerow.Row {
	r := testRow("bad")
	r.Timestamp = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	return r
}

func TestFitBatchReturnsTheMarshalErrorWithNothingKept(t *testing.T) {
	rows := []usagerow.Row{testRow("a"), unmarshalable()}
	kept, oversize, raw, left, err := fitBatch("id", "", rows, 1<<20)
	if err == nil || kept != nil || oversize != nil || raw != nil || left != 0 {
		t.Errorf("fitBatch = %v kept, %v oversize, %q, left %d, %v; want the error and nothing else", kept, oversize, raw, left, err)
	}
}

func TestFitNewestReturnsTheMarshalError(t *testing.T) {
	good := testRow("a")
	// The bisection's probe marshals a two-row suffix that holds the bad row.
	n, raw, err := fitNewest("id", "", []usagerow.Row{good, unmarshalable(), good}, 1<<20)
	if err == nil || n != 0 || raw != nil {
		t.Errorf("fitNewest = %d, %q, %v; want the error and nothing else", n, raw, err)
	}
	// With one row the bisection never probes; the final marshal reports it.
	n, raw, err = fitNewest("id", "", []usagerow.Row{unmarshalable()}, 1<<20)
	if err == nil || n != 0 || raw != nil {
		t.Errorf("fitNewest of one bad row = %d, %q, %v; want the error and nothing else", n, raw, err)
	}
}
