//go:build unix

package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// batchFile reads batch number's file from stateDir's Outbox.
func batchFile(t *testing.T, stateDir string, number int) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(stateDir, "outbox", fmt.Sprintf("%08d.json", number)))
	if err != nil {
		t.Fatalf("read batch %d: %v", number, err)
	}
	return raw
}

func TestABatchStagedWithADestinationCarriesItOnDiskAndInPending(t *testing.T) {
	s, stateDir := newStore(t)

	res := mustStage(t, s.WithDestination("sha256:aa"), rows("req_1"))

	bs := mustPending(t, s)
	if len(bs) != 1 || bs[0].Destination != "sha256:aa" {
		t.Fatalf("pending = %+v, want one batch bound to sha256:aa", bs)
	}
	var doc struct {
		Destination string `json:"destination"`
	}
	if err := json.Unmarshal(batchFile(t, stateDir, res.Batch), &doc); err != nil || doc.Destination != "sha256:aa" {
		t.Errorf("batch file destination = %q (%v), want sha256:aa", doc.Destination, err)
	}
}

func TestABatchStagedWithNoDestinationIsUnboundAndWritesNoDestinationField(t *testing.T) {
	s, stateDir := newStore(t)

	res := mustStage(t, s, rows("req_1"))

	if bs := mustPending(t, s); len(bs) != 1 || bs[0].Destination != "" {
		t.Fatalf("pending = %+v, want one unbound batch", bs)
	}
	if raw := batchFile(t, stateDir, res.Batch); strings.Contains(string(raw), "destination") {
		t.Errorf("an unbound batch file names a destination: %s", raw)
	}
}

func TestBindRebindsABatchKeepingItsIDAndRows(t *testing.T) {
	s, stateDir := newStore(t)
	mustStage(t, s.WithDestination("sha256:aa"), rows("req_1", "req_2"))
	before := mustPending(t, s)[0]

	bound, ok, err := s.Bind(before, "sha256:bb")
	if err != nil || !ok {
		t.Fatalf("Bind = %v, %v, want the batch bound", ok, err)
	}
	if bound.Destination != "sha256:bb" || bound.ID != before.ID {
		t.Errorf("Bind returned %+v, want id %s bound to sha256:bb", bound, before.ID)
	}
	after := mustPending(t, s)
	if len(after) != 1 {
		t.Fatalf("pending after Bind = %d batches, want 1", len(after))
	}
	got := after[0]
	if got.Destination != "sha256:bb" || got.ID != before.ID || got.Number != before.Number {
		t.Errorf("pending after Bind = %+v, want batch %d id %s bound to sha256:bb", got, before.Number, before.ID)
	}
	if !reflect.DeepEqual(got.Rows, before.Rows) {
		t.Errorf("Bind changed the batch's rows: %+v, want %+v", got, before)
	}
	if got.Bytes != bound.Bytes || int64(len(batchFile(t, stateDir, got.Number))) != got.Bytes {
		t.Errorf("Bind returned %d bytes, the file holds %d", bound.Bytes, got.Bytes)
	}
	if err := s.Ack(bound); err != nil {
		t.Fatalf("Ack: %v", err)
	}
	if bs := mustPending(t, s); len(bs) != 0 {
		t.Errorf("pending after acknowledging the rebound batch = %d, want 0", len(bs))
	}
}

func TestBindLeavesABatchThatIsGoneOrReplacedAlone(t *testing.T) {
	s, _ := newStore(t)
	mustStage(t, s, rows("req_1"))
	b := mustPending(t, s)[0]
	if err := s.Ack(b); err != nil {
		t.Fatalf("Ack: %v", err)
	}

	if _, ok, err := s.Bind(b, "sha256:bb"); err != nil || ok {
		t.Errorf("Bind of an acknowledged batch = %v, %v, want not bound and no error", ok, err)
	}

	mustStage(t, s, rows("req_2"))
	later := mustPending(t, s)[0]
	if later.Number != b.Number {
		t.Fatalf("the later batch is %d, want it to reuse %d", later.Number, b.Number)
	}
	if _, ok, err := s.Bind(b, "sha256:bb"); err != nil || ok {
		t.Errorf("Bind of a batch whose number a later one reuses = %v, %v, want not bound", ok, err)
	}
	if got := mustPending(t, s)[0]; got.Destination != "" {
		t.Errorf("the later batch was bound to %q, want it left unbound", got.Destination)
	}
}

func TestABatchFileWithoutADestinationFieldReadsAsUnbound(t *testing.T) {
	s, stateDir := newStore(t)
	odir := filepath.Join(stateDir, "outbox")
	if err := os.MkdirAll(odir, 0o700); err != nil {
		t.Fatal(err)
	}
	doc := `{"version":2,"id":"0123","rows":[{"request_id":"req_1"}]}` + "\n"
	if err := os.WriteFile(filepath.Join(odir, "00000001.json"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	bs := mustPending(t, s)
	if len(bs) != 1 || bs[0].Destination != "" || bs[0].ID != "0123" {
		t.Fatalf("pending = %+v, want the batch, unbound", bs)
	}
	bound, ok, err := s.Bind(bs[0], "sha256:aa")
	if err != nil || !ok || bound.Destination != "sha256:aa" {
		t.Fatalf("Bind = %+v, %v, %v, want it bound", bound, ok, err)
	}
	if got := mustPending(t, s); len(got) != 1 || got[0].Destination != "sha256:aa" {
		t.Errorf("pending after Bind = %+v, want the batch bound to sha256:aa", got)
	}
}

func TestWithDestinationLeavesTheStoreItWasCalledOnStagingUnbound(t *testing.T) {
	s, _ := newStore(t)
	_ = s.WithDestination("sha256:aa")

	mustStage(t, s, rows("req_1"))

	if bs := mustPending(t, s); len(bs) != 1 || bs[0].Destination != "" {
		t.Errorf("pending = %+v, want one unbound batch", bs)
	}
}
