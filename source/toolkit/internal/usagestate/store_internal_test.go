//go:build unix

package usagestate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
)

func testRow(id string) usage.Row {
	return usage.Row{Harness: usage.Harness, SessionID: "sess-1", MessageID: id, Model: "m"}
}

// unmarshalableRow holds a timestamp JSON cannot encode.
func unmarshalableRow(id string) usage.Row {
	r := testRow(id)
	r.Timestamp = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	return r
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

// rowOfBatchSize returns a row whose batch, alone, serialises to exactly size
// bytes.
func rowOfBatchSize(t *testing.T, size int) usage.Row {
	t.Helper()
	id, err := newBatchID()
	if err != nil {
		t.Fatal(err)
	}
	r := testRow("m1")
	k := []Key{{FileKey: "f", MessageID: "m1"}}
	base, err := marshalBatch(id, "", k, []usage.Row{r})
	if err != nil {
		t.Fatal(err)
	}
	r.Cwd = strings.Repeat("x", size-len(base))
	raw, err := marshalBatch(id, "", k, []usage.Row{r})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != size {
		t.Fatalf("batch is %d bytes, want %d", len(raw), size)
	}
	return r
}

func TestStageFileReportsNothingRecordedOrFullWhenABatchCannotBeSerialised(t *testing.T) {
	s := &Store{dir: t.TempDir()}
	recorded, full, err := s.stageFile("f", []usage.Row{unmarshalableRow("m1")}, newLedger(), &outbox{pending: map[Key]struct{}{}}, &StageResult{})
	if err == nil {
		t.Fatal("stageFile returned no error")
	}
	if recorded || full {
		t.Errorf("stageFile = (recorded %v, full %v), want neither beside the error", recorded, full)
	}
}

func TestStageFileReportsNothingRecordedOrFullWhenTheBatchCannotBeWritten(t *testing.T) {
	notRoot(t)
	dir := t.TempDir()
	if err := os.Mkdir(outboxDir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	readOnlyDir(t, outboxDir(dir))
	s := &Store{dir: dir}
	led := newLedger()
	recorded, full, err := s.stageFile("f", []usage.Row{testRow("m1")}, led, &outbox{pending: map[Key]struct{}{}}, &StageResult{})
	if err == nil {
		t.Fatal("stageFile returned no error")
	}
	if recorded || full {
		t.Errorf("stageFile = (recorded %v, full %v), want neither beside the error", recorded, full)
	}
	if led.has("f", "m1") {
		t.Error("the Ledger recorded a row whose batch was not written")
	}
}

func TestStageFileReportsNothingRecordedOrFullWhenTheAfterBatchWriteHookFails(t *testing.T) {
	hookErr := errors.New("hook")
	s := &Store{dir: t.TempDir(), hooks: Hooks{AfterBatchWrite: func() error { return hookErr }}}
	led := newLedger()
	recorded, full, err := s.stageFile("f", []usage.Row{testRow("m1")}, led, &outbox{pending: map[Key]struct{}{}}, &StageResult{})
	if !errors.Is(err, hookErr) {
		t.Fatalf("stageFile error = %v, want the hook's", err)
	}
	if recorded || full {
		t.Errorf("stageFile = (recorded %v, full %v), want neither beside the error", recorded, full)
	}
	if led.has("f", "m1") {
		t.Error("the Ledger recorded a row whose hook failed")
	}
}

func TestARowWhoseBatchAloneFillsTheOutboxLimitExactlyIsDeferredNotRejected(t *testing.T) {
	s := &Store{dir: t.TempDir()}
	ob := &outbox{pending: map[Key]struct{}{}, bytes: 1}
	var res StageResult
	recorded, full, err := s.stageFile("f", []usage.Row{rowOfBatchSize(t, int(outboxLimit))}, newLedger(), ob, &res)
	if err != nil {
		t.Fatal(err)
	}
	if !full || recorded || res.Deferred != 1 || res.Rejected != 0 {
		t.Errorf("stageFile = (recorded %v, full %v), result %+v, want the row deferred and not rejected", recorded, full, res)
	}
}

func TestARowWhoseBatchAloneExceedsTheOutboxLimitByOneByteIsRejected(t *testing.T) {
	s := &Store{dir: t.TempDir()}
	ob := &outbox{pending: map[Key]struct{}{}, bytes: 1}
	var res StageResult
	recorded, full, err := s.stageFile("f", []usage.Row{rowOfBatchSize(t, int(outboxLimit)+1)}, newLedger(), ob, &res)
	if err != nil {
		t.Fatal(err)
	}
	if full || !recorded || res.Deferred != 0 || res.Rejected != 1 {
		t.Errorf("stageFile = (recorded %v, full %v), result %+v, want the row rejected and recorded", recorded, full, res)
	}
}

func TestAStageThatHandsOffNoFileWritesNoScanStamps(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := ScannedFile{FileKey: "f", Rows: []usage.Row{testRow("m1")}}
	if _, err := s.StageScannedSession(ctx, []ScannedFile{f}); !errors.Is(err, context.Canceled) {
		t.Fatalf("StageScannedSession error = %v, want the context's", err)
	}
	if _, err := os.Stat(filepath.Join(dir, scanFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stat scan file: %v, want it absent", err)
	}
}

// unlockableStore returns a Store whose directory cannot take the lock file.
func unlockableStore(t *testing.T) *Store {
	t.Helper()
	notRoot(t)
	dir := t.TempDir()
	readOnlyDir(t, dir)
	return &Store{dir: dir}
}

func TestPruneScanStampsDropsNothingWhenTheLockCannotBeTaken(t *testing.T) {
	dropped, err := unlockableStore(t).PruneScanStamps()
	if err == nil {
		t.Fatal("PruneScanStamps returned no error")
	}
	if dropped != 0 {
		t.Errorf("dropped = %d, want 0 beside the error", dropped)
	}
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
	s, err := Open(dir)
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
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Stage("f", []usage.Row{testRow("m1")}); err != nil {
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
