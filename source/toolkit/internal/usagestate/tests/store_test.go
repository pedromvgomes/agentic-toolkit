//go:build unix

package tests

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

func TestRowsAlreadyPendingAreSkipped(t *testing.T) {
	s, _ := newStore(t)
	ids := idRange(0, 5)

	first := mustStage(t, s, rows(ids...))
	if first.Staged != 5 || first.Skipped != 0 || first.Batch == 0 {
		t.Fatalf("first Stage = %+v, want 5 staged in a batch", first)
	}
	second := mustStage(t, s, rows(append(ids, "req_new")...))
	if second.Staged != 1 || second.Skipped != 5 {
		t.Errorf("second Stage = %+v, want only the new row staged and 5 skipped", second)
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s)), append(ids, "req_new"))
}

func TestARowGivenAgainAfterItsBatchIsAcknowledgedIsStagedAgain(t *testing.T) {
	s, _ := newStore(t)
	mustStage(t, s, rows("req_1", "req_2"))
	for _, b := range mustPending(t, s) {
		if err := s.Ack(b); err != nil {
			t.Fatalf("Ack: %v", err)
		}
	}
	res := mustStage(t, s, rows("req_1", "req_2"))
	if res.Staged != 2 || res.Skipped != 0 {
		t.Errorf("Stage after ack = %+v, want both rows staged again", res)
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, mustPending(t, s)), []string{"req_1", "req_2"})
}

func TestARepeatedRequestIDInOneCallIsStagedOnce(t *testing.T) {
	s, _ := newStore(t)

	in := rows("req_1", "req_2", "req_1")
	in[2].OutputTokens = 99
	res := mustStage(t, s, in)
	if res.Staged != 2 || res.Skipped != 1 {
		t.Errorf("Stage = %+v, want 2 staged and 1 skipped", res)
	}
	bs := mustPending(t, s)
	assertExactlyOnce(t, "pending", pendingIDs(t, bs), []string{"req_1", "req_2"})
	for _, r := range bs[0].Rows {
		if r.RequestID == "req_1" && r.OutputTokens != 7 {
			t.Errorf("req_1 output = %d, want the first occurrence's 7", r.OutputTokens)
		}
	}
}

func TestUnacknowledgedBatchIsPendingAgainOnTheNextCycle(t *testing.T) {
	s, _ := newStore(t)

	mustStage(t, s, rows("req_1", "req_2"))
	first := mustPending(t, s)
	if len(first) != 1 {
		t.Fatalf("pending = %d batches, want 1", len(first))
	}
	// The send fails: no Ack. The next cycle stages more and reads the Outbox again.
	mustStage(t, s, rows("req_1", "req_2", "req_3"))
	second := mustPending(t, s)
	if len(second) != 2 {
		t.Fatalf("pending on the next cycle = %d batches, want 2", len(second))
	}
	if !reflect.DeepEqual(second[0], first[0]) {
		t.Errorf("the unsent batch changed between cycles:\n got %+v\nwant %+v", second[0], first[0])
	}
	if second[0].Number >= second[1].Number {
		t.Errorf("batches not oldest first: %d then %d", second[0].Number, second[1].Number)
	}
	assertExactlyOnce(t, "pending", pendingIDs(t, second), []string{"req_1", "req_2", "req_3"})

	if err := s.Ack(second[0]); err != nil {
		t.Fatalf("Ack: %v", err)
	}
	third := mustPending(t, s)
	if len(third) != 1 || third[0].ID != second[1].ID {
		t.Errorf("after acking the oldest, pending = %+v, want only the newer batch", third)
	}
}

func TestAckingAnAlreadyAcknowledgedBatchIsHarmless(t *testing.T) {
	s, _ := newStore(t)

	mustStage(t, s, rows("req_1"))
	b := mustPending(t, s)[0]
	if err := s.Ack(b); err != nil {
		t.Fatalf("Ack: %v", err)
	}
	if err := s.Ack(b); err != nil {
		t.Errorf("second Ack: %v, want nil", err)
	}
}

func TestAckLeavesALaterBatchThatReusesTheNumber(t *testing.T) {
	s, _ := newStore(t)

	mustStage(t, s, rows("req_1"))
	old := mustPending(t, s)[0]
	if err := s.Ack(old); err != nil {
		t.Fatalf("Ack: %v", err)
	}
	mustStage(t, s, rows("req_2"))
	later := mustPending(t, s)
	if len(later) != 1 {
		t.Fatalf("pending = %d batches, want 1", len(later))
	}
	if later[0].Number != old.Number {
		t.Fatalf("the later batch took number %d, want the acknowledged batch's %d", later[0].Number, old.Number)
	}
	if later[0].ID == old.ID {
		t.Fatalf("the later batch reuses the acknowledged batch's id %q", old.ID)
	}

	if err := s.Ack(old); err != nil {
		t.Fatalf("stale Ack: %v", err)
	}
	after := mustPending(t, s)
	if len(after) != 1 || after[0].ID != later[0].ID {
		t.Errorf("a stale Ack removed the later batch: pending = %+v", after)
	}
}

func TestStateUnderXDGStateHomeLeavesTheWorkingTreeUntouched(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	before := treeListing(t, wd)

	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	dir, err := usagestate.Dir()
	if err != nil {
		t.Fatalf("Dir: %v", err)
	}
	if want := filepath.Join(home, "agentic-toolkit", "usage"); dir != want {
		t.Fatalf("Dir = %q, want %q", dir, want)
	}
	s, err := usagestate.Open(dir, testBound)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	res := mustStage(t, s, rows("req_1", "req_2"))
	mustStats(t, s)

	for _, name := range []string{"usage.lock", "outbox"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s not under XDG_STATE_HOME: %v", name, err)
		}
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat state dir: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("state dir mode = %o, want 700", perm)
	}
	batchInfo, err := os.Stat(filepath.Join(dir, "outbox", fmt.Sprintf("%08d.json", res.Batch)))
	if err != nil {
		t.Fatalf("stat batch: %v", err)
	}
	if perm := batchInfo.Mode().Perm(); perm != 0o600 {
		t.Errorf("batch mode = %o, want 600", perm)
	}

	after := treeListing(t, wd)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("the working tree changed:\nbefore %v\n after %v", before, after)
	}
}

// treeListing lists every path under root, relative to it.
func treeListing(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		out = append(out, rel)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	sort.Strings(out)
	return out
}

func TestStageOverASoundOutboxQuarantinesNothing(t *testing.T) {
	s, _ := newStore(t)

	mustStage(t, s, rows("req_1"))
	res := mustStage(t, s, rows("req_1", "req_2"))
	if len(res.Quarantined) != 0 {
		t.Errorf("Stage over a sound Outbox quarantined %v, want nothing", res.Quarantined)
	}
	if st := mustStats(t, s); len(st.Quarantined) != 0 {
		t.Errorf("Stats.Quarantined = %v, want nothing", st.Quarantined)
	}
}

func TestStageWithNothingToStageWritesNothing(t *testing.T) {
	s, stateDir := newStore(t)

	res := mustStage(t, s, nil)
	if res.Batch != 0 || res.Staged != 0 {
		t.Errorf("Stage of no rows = %+v, want nothing done", res)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "outbox")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Stage of no rows created the Outbox: %v", err)
	}
}

// writeBatchFile writes a well-formed batch document named name into the
// Outbox, holding one row with request id.
func writeBatchFile(t *testing.T, stateDir, name, id, requestID string) {
	t.Helper()
	doc := map[string]any{
		"version": 2,
		"id":      id,
		"rows":    []usagerow.Row{row(requestID)},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal batch: %v", err)
	}
	outbox := filepath.Join(stateDir, "outbox")
	if err := os.MkdirAll(outbox, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outbox, name), raw, 0o600); err != nil {
		t.Fatalf("write batch: %v", err)
	}
}

func TestOutboxFilesWithoutABatchNumberAreIgnoredAndKept(t *testing.T) {
	s, stateDir := newStore(t)
	mustStage(t, s, rows("req_1"))

	// Well-formed batch documents under names that carry no batch number.
	strays := []string{".json", "notes.txt"}
	for i, name := range strays {
		writeBatchFile(t, stateDir, name, "stray"+strconv.Itoa(i), "req_stray"+strconv.Itoa(i))
	}

	bs := mustPending(t, s)
	if got := pendingIDs(t, bs); !reflect.DeepEqual(got, []string{"req_1"}) {
		t.Errorf("pending beside stray files = %v, want only req_1", got)
	}
	if st := mustStats(t, s); st.PendingBatches != 1 || len(st.Quarantined) != 0 {
		t.Errorf("Stats = %+v, want 1 batch pending and nothing quarantined", st)
	}
	for _, name := range strays {
		if _, err := os.Stat(filepath.Join(stateDir, "outbox", name)); err != nil {
			t.Errorf("stray file %s was not left in place: %v", name, err)
		}
	}
}

func TestPendingOrdersBatchesByNumberNotByFileName(t *testing.T) {
	s, stateDir := newStore(t)
	// "10.json" sorts before "2.json" by name.
	writeBatchFile(t, stateDir, "10.json", "ten", "req_10")
	writeBatchFile(t, stateDir, "2.json", "two", "req_2")

	bs := mustPending(t, s)
	var numbers []int
	for _, b := range bs {
		numbers = append(numbers, b.Number)
	}
	if !reflect.DeepEqual(numbers, []int{2, 10}) {
		t.Errorf("pending batch numbers = %v, want [2 10]", numbers)
	}
	if res := mustStage(t, s, rows("req_new")); res.Batch != 11 {
		t.Errorf("new batch number = %d, want 11, one past the highest", res.Batch)
	}
}

func TestStatsListsQuarantinedFilesSortedByPath(t *testing.T) {
	s, stateDir := newStore(t)
	mustStage(t, s, rows("req_1"))

	// The state directory is listed before its Outbox, and this name sorts
	// after every path under outbox/.
	late := filepath.Join(stateDir, "zzz.corrupt-1")
	if err := os.WriteFile(late, []byte("x"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "outbox", "00000099.json"), []byte("garbage"), 0o600); err != nil {
		t.Fatalf("write batch: %v", err)
	}

	st := mustStats(t, s)
	if len(st.Quarantined) != 2 || !sort.StringsAreSorted(st.Quarantined) {
		t.Errorf("Stats.Quarantined = %v, want 2 paths in sorted order", st.Quarantined)
	}
}
