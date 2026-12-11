//go:build unix

package tests

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// sessionFiles creates a transcript per name, each with a line so its stamp is not
// the zero stamp, and returns their paths.
func sessionFiles(t *testing.T, dir string, names ...string) []string {
	t.Helper()
	out := make([]string, 0, len(names))
	for _, n := range names {
		f := transcript(t, dir, n)
		writeFile(t, f, "line\n")
		out = append(out, f)
	}
	return out
}

func mustRecords(t *testing.T, s *usagestate.Store) map[string]usagestate.ScanRecord {
	t.Helper()
	recs, err := s.ScanRecords()
	if err != nil {
		t.Fatalf("ScanRecords: %v", err)
	}
	return recs
}

func TestStageScannedSessionWritesTheLedgerAndStampsOnceAfterEveryFileIsStaged(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	files := sessionFiles(t, t.TempDir(), "a.jsonl", "b.jsonl", "c.jsonl")
	writes := 0
	// Each batch write observes the state before the Ledger and the stamps
	// are written: neither may exist until every file is staged.
	observe := func() error {
		writes++
		for _, name := range []string{"ledger.json", "scan.json"} {
			if _, err := os.Stat(filepath.Join(stateDir, name)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("batch write %d: %s exists (%v), want it written once after every file", writes, name, err)
			}
		}
		return nil
	}
	s, err := usagestate.OpenWith(stateDir, usagestate.Hooks{AfterBatchWrite: observe})
	if err != nil {
		t.Fatalf("OpenWith: %v", err)
	}

	var in []usagestate.ScannedFile
	for i, f := range files {
		in = append(in, usagestate.ScannedFile{
			FileKey: f,
			Stamp:   stampOf(t, f),
			Resume:  usage.Resume{Offset: 5, Digest: f},
			Rows:    rows(idRange(i*2, i*2+2)...),
		})
	}
	res, err := s.StageScannedSession(context.Background(), in)
	if err != nil {
		t.Fatalf("StageScannedSession: %v", err)
	}
	if writes != 3 || res.Staged != 6 {
		t.Errorf("StageScannedSession = %+v after %d batch writes, want 6 rows staged in 3 batches", res, writes)
	}
	recs := mustRecords(t, s)
	led := ledgerOnDisk(t, stateDir)
	for i, f := range in {
		if want := (usagestate.ScanRecord{Stamp: f.Stamp, Resume: f.Resume}); !reflect.DeepEqual(recs[f.FileKey], want) {
			t.Errorf("record of file %d = %+v, want %+v", i, recs[f.FileKey], want)
		}
		if want := idRange(i*2, i*2+2); !reflect.DeepEqual(led[f.FileKey], want) {
			t.Errorf("Ledger of file %d = %v, want %v", i, led[f.FileKey], want)
		}
	}
}

func TestStageScannedSessionStampsOnlyTheFilesStagedWholeWhenTheOutboxFills(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	files := sessionFiles(t, tdir, "a.jsonl", "b.jsonl", "c.jsonl")
	in := []usagestate.ScannedFile{
		{FileKey: files[0], Stamp: stampOf(t, files[0]), Rows: rows("msg_a")},
		{FileKey: files[1], Stamp: stampOf(t, files[1]), Rows: bulkyRows(4, 11<<20)},
		{FileKey: files[2], Stamp: stampOf(t, files[2]), Rows: rows("msg_c")},
	}

	res, err := s.StageScannedSession(context.Background(), in)
	if !errors.Is(err, usagestate.ErrOutboxFull) {
		t.Fatalf("StageScannedSession err = %v, want ErrOutboxFull", err)
	}
	if res.Deferred == 0 || res.Staged < 2 {
		t.Fatalf("StageScannedSession = %+v, want the first file and a prefix of the second staged, the rest deferred", res)
	}
	stamps := mustStamps(t, s)
	if stamps[files[0]] != stampOf(t, files[0]) {
		t.Error("no stamp for the file staged whole before the Outbox filled")
	}
	for _, f := range files[1:] {
		if st, ok := stamps[f]; ok {
			t.Errorf("stamp %+v recorded for %s, which was not staged whole", st, f)
		}
	}
	led := ledgerOnDisk(t, stateDir)
	if !reflect.DeepEqual(led[files[0]], []string{"msg_a"}) {
		t.Errorf("Ledger of the first file = %v, want [msg_a]", led[files[0]])
	}
	if got := len(led[files[1]]); got == 0 || got >= 4 {
		t.Errorf("Ledger of the second file holds %d ids, want exactly its staged prefix", got)
	}
	if got := led[files[2]]; len(got) != 0 {
		t.Errorf("Ledger of the file after the full one = %v, want nothing", got)
	}
	if got := pendingIDs(t, mustPending(t, s), files[2]); len(got) != 0 {
		t.Errorf("pending rows of the file after the full one = %v, want none", got)
	}
}

func TestStageScannedSessionKeepsTheFilesBeforeAnErrorAndStampsNoLaterOne(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	files := sessionFiles(t, t.TempDir(), "a.jsonl", "b.jsonl")
	failure := errors.New("injected")
	writes := 0
	failSecond := func() error {
		writes++
		if writes == 2 {
			return failure
		}
		return nil
	}
	s, err := usagestate.OpenWith(stateDir, usagestate.Hooks{AfterBatchWrite: failSecond})
	if err != nil {
		t.Fatalf("OpenWith: %v", err)
	}
	in := []usagestate.ScannedFile{
		{FileKey: files[0], Stamp: stampOf(t, files[0]), Rows: rows("msg_a")},
		{FileKey: files[1], Stamp: stampOf(t, files[1]), Rows: rows("msg_b")},
	}

	if _, err := s.StageScannedSession(context.Background(), in); !errors.Is(err, failure) {
		t.Fatalf("StageScannedSession err = %v, want the injected failure", err)
	}
	stamps := mustStamps(t, s)
	if stamps[files[0]] != stampOf(t, files[0]) {
		t.Error("no stamp for the file staged before the error")
	}
	if st, ok := stamps[files[1]]; ok {
		t.Errorf("stamp %+v recorded for the file the error stopped", st)
	}
	led := ledgerOnDisk(t, stateDir)
	if !reflect.DeepEqual(led[files[0]], []string{"msg_a"}) {
		t.Errorf("Ledger of the first file = %v, want [msg_a]", led[files[0]])
	}
	if got := led[files[1]]; len(got) != 0 {
		t.Errorf("Ledger of the file the error stopped = %v, want its rows pending but unrecorded", got)
	}
	if got := pendingIDs(t, mustPending(t, s), files[1]); !reflect.DeepEqual(got, []string{"msg_b"}) {
		t.Errorf("pending rows of the file the error stopped = %v, want [msg_b]", got)
	}
}

func TestStageScannedSessionStagesNoFileAfterItsContextEnds(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	files := sessionFiles(t, t.TempDir(), "a.jsonl", "b.jsonl")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := usagestate.OpenWith(stateDir, usagestate.Hooks{AfterBatchWrite: func() error { cancel(); return nil }})
	if err != nil {
		t.Fatalf("OpenWith: %v", err)
	}
	in := []usagestate.ScannedFile{
		{FileKey: files[0], Stamp: stampOf(t, files[0]), Rows: rows("msg_a")},
		{FileKey: files[1], Stamp: stampOf(t, files[1]), Rows: rows("msg_b")},
	}

	res, err := s.StageScannedSession(ctx, in)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("StageScannedSession err = %v, want context.Canceled", err)
	}
	if res.Staged != 1 {
		t.Errorf("StageScannedSession = %+v, want only the first file staged", res)
	}
	stamps := mustStamps(t, s)
	if stamps[files[0]] != stampOf(t, files[0]) {
		t.Error("no stamp for the file staged before the context ended")
	}
	if _, ok := stamps[files[1]]; ok {
		t.Error("stamp recorded for a file never reached")
	}
	if got := pendingIDs(t, mustPending(t, s), files[1]); len(got) != 0 {
		t.Errorf("pending rows of the file never reached = %v, want none", got)
	}
}
