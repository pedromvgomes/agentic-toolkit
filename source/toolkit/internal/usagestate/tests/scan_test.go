//go:build unix

package tests

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// stampOf stats path and returns its scan stamp.
func stampOf(t *testing.T, path string) usagestate.ScanStamp {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return usagestate.StampOf(fi)
}

func mustStamps(t *testing.T, s *usagestate.Store) map[string]usagestate.ScanStamp {
	t.Helper()
	stamps, err := s.ScanStamps()
	if err != nil {
		t.Fatalf("ScanStamps: %v", err)
	}
	return stamps
}

func mustStageScanned(t *testing.T, s *usagestate.Store, file string, ids ...string) usagestate.StageResult {
	t.Helper()
	res, err := s.StageScanned(file, stampOf(t, file), rows(ids...))
	if err != nil {
		t.Fatalf("StageScanned: %v", err)
	}
	return res
}

func TestStageScannedRecordsTheStampAnUnchangedTranscriptMatches(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	writeFile(t, file, "one line\n")

	if got := mustStamps(t, s); len(got) != 0 {
		t.Fatalf("stamps before any scan = %v, want none", got)
	}
	res := mustStageScanned(t, s, file, "msg_1")
	if res.Staged != 1 {
		t.Errorf("StageScanned = %+v, want 1 staged", res)
	}
	stamps := mustStamps(t, s)
	if stamps[file] != stampOf(t, file) {
		t.Errorf("stamp = %+v, want the transcript's %+v", stamps[file], stampOf(t, file))
	}
	if got := ledgerOnDisk(t, stateDir)[file]; !reflect.DeepEqual(got, []string{"msg_1"}) {
		t.Errorf("Ledger = %v, want [msg_1]", got)
	}

	writeFile(t, file, "one line\nanother line\n")
	if mustStamps(t, s)[file] == stampOf(t, file) {
		t.Error("an appended transcript still matches its recorded stamp")
	}
}

func TestStageScannedWithNothingNewStillRecordsTheStamp(t *testing.T) {
	s, _, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	mustStage(t, s, file, rows("msg_1"))

	res := mustStageScanned(t, s, file, "msg_1")
	if res.Staged != 0 || res.Batch != 0 {
		t.Errorf("StageScanned = %+v, want nothing staged", res)
	}
	if mustStamps(t, s)[file] != stampOf(t, file) {
		t.Error("no stamp recorded for a transcript whose rows are all handed off")
	}
}

func TestStageScannedRecordsNoStampWhenTheOutboxIsFull(t *testing.T) {
	s, _, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")

	res, err := s.StageScanned(file, stampOf(t, file), bulkyRows(4, 11<<20))
	if !errors.Is(err, usagestate.ErrOutboxFull) {
		t.Fatalf("StageScanned err = %v, want ErrOutboxFull", err)
	}
	if res.Deferred == 0 {
		t.Fatalf("StageScanned = %+v, want rows deferred", res)
	}
	if st, ok := mustStamps(t, s)[file]; ok {
		t.Errorf("stamp %+v recorded with rows deferred, want none so the next scan parses again", st)
	}
}

func TestPlainStageRecordsNoStamp(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	mustStage(t, s, file, rows("msg_1"))
	assertAbsent(t, filepath.Join(stateDir, "scan.json"))
	if got := mustStamps(t, s); len(got) != 0 {
		t.Errorf("stamps after Stage = %v, want none", got)
	}
}

func TestStampOfADeletedTranscriptIsDropped(t *testing.T) {
	s, _, tdir := newStore(t)
	gone := transcript(t, tdir, "gone.jsonl")
	kept := transcript(t, tdir, "kept.jsonl")
	mustStageScanned(t, s, gone, "msg_1")
	if err := os.Remove(gone); err != nil {
		t.Fatalf("remove: %v", err)
	}

	mustStageScanned(t, s, kept, "msg_2")
	if _, ok := mustStamps(t, s)[gone]; !ok {
		t.Error("StageScanned dropped a stamp, want pruning left to PruneScanStamps")
	}
	dropped, err := s.PruneScanStamps()
	if err != nil {
		t.Fatalf("PruneScanStamps: %v", err)
	}
	if dropped != 1 {
		t.Errorf("PruneScanStamps dropped %d, want 1", dropped)
	}
	stamps := mustStamps(t, s)
	if _, ok := stamps[gone]; ok {
		t.Error("the deleted transcript's stamp is still recorded")
	}
	if _, ok := stamps[kept]; !ok {
		t.Error("the stamp just recorded is missing")
	}
}

func TestCorruptScanFileReadsAsNoStampsAndIsQuarantinedByTheNextStage(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	scanPath := filepath.Join(stateDir, "scan.json")
	writeFile(t, scanPath, "{not json")

	if got := mustStamps(t, s); len(got) != 0 {
		t.Errorf("stamps over a corrupt file = %v, want none", got)
	}
	assertFileHolds(t, scanPath, "{not json")

	res := mustStageScanned(t, s, file, "msg_1")
	if res.Staged != 1 {
		t.Errorf("StageScanned over a corrupt scan file = %+v, want 1 staged", res)
	}
	if len(res.Quarantined) != 1 || !strings.HasPrefix(res.Quarantined[0], scanPath+".corrupt-") {
		t.Fatalf("Quarantined = %v, want the scan file moved aside", res.Quarantined)
	}
	assertFileHolds(t, res.Quarantined[0], "{not json")
	if mustStamps(t, s)[file] != stampOf(t, file) {
		t.Error("no stamp recorded in the fresh scan file")
	}
	if st := mustStats(t, s); !reflect.DeepEqual(st.Quarantined, res.Quarantined) {
		t.Errorf("Stats.Quarantined = %v, want %v", st.Quarantined, res.Quarantined)
	}
}

func TestScanFileOfAnotherVersionIsQuarantined(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	writeFile(t, filepath.Join(stateDir, "scan.json"), `{"version": 2, "files": {}}`)

	res := mustStageScanned(t, s, file, "msg_1")
	if len(res.Quarantined) != 1 {
		t.Errorf("Quarantined = %v, want the scan file moved aside", res.Quarantined)
	}
}

func TestScanStampsReturnsErrBusyWhileAnotherHolderKeepsTheLock(t *testing.T) {
	s, stateDir, _ := newStore(t)
	holdLock(t, filepath.Join(stateDir, "usage.lock"))
	if _, err := s.ScanStamps(); !errors.Is(err, usagestate.ErrBusy) {
		t.Errorf("ScanStamps under a held lock: err = %v, want ErrBusy", err)
	}
}
