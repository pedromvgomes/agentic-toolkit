//go:build unix

package tests

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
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

func TestStageScannedFromRecordsTheResumePointBesideTheStamp(t *testing.T) {
	s, _, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	writeFile(t, file, "one line\n")
	resume := usage.Resume{Offset: 9, Digest: "abc"}

	if _, err := s.StageScannedFrom(file, stampOf(t, file), resume, rows("msg_1")); err != nil {
		t.Fatalf("StageScannedFrom: %v", err)
	}
	recs, err := s.ScanRecords()
	if err != nil {
		t.Fatalf("ScanRecords: %v", err)
	}
	if want := (usagestate.ScanRecord{Stamp: stampOf(t, file), Resume: resume}); !reflect.DeepEqual(recs[file], want) {
		t.Errorf("record = %+v, want %+v", recs[file], want)
	}
	if mustStamps(t, s)[file] != stampOf(t, file) {
		t.Error("ScanStamps does not return the stamp recorded beside the resume point")
	}
}

func TestAResumePointKeepsItsStoppedMessageIDsAcrossAWrite(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	writeFile(t, file, "one line\n")
	resume := usage.Resume{Offset: 9, Digest: "abc", StoppedIDs: []string{"msg_a", "msg_b"}}

	if _, err := s.StageScannedFrom(file, stampOf(t, file), resume, rows("msg_1")); err != nil {
		t.Fatalf("StageScannedFrom: %v", err)
	}
	recs, err := s.ScanRecords()
	if err != nil {
		t.Fatalf("ScanRecords: %v", err)
	}
	if !reflect.DeepEqual(recs[file].Resume, resume) {
		t.Errorf("Resume = %+v, want %+v", recs[file].Resume, resume)
	}
	raw, err := os.ReadFile(filepath.Join(stateDir, "scan.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"resume_stopped_ids"`) {
		t.Errorf("scan.json = %s, want the stopped ids under resume_stopped_ids", raw)
	}
}

func TestAScanEntryWithoutStoppedMessageIDsResumesWithNone(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	raw, err := json.Marshal(map[string]any{
		"version": 1,
		"files": map[string]any{file: map[string]any{
			"size": 12, "mtime_ns": 34, "resume_offset": 9, "resume_digest": "abc",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(stateDir, "scan.json"), string(raw))

	recs, err := s.ScanRecords()
	if err != nil {
		t.Fatalf("ScanRecords: %v", err)
	}
	if got := recs[file].Resume; got.Offset != 9 || len(got.StoppedIDs) != 0 {
		t.Errorf("Resume = %+v, want offset 9 and no stopped ids", got)
	}
}

func TestStageScannedRecordsAResumePointAtByteZero(t *testing.T) {
	s, _, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	writeFile(t, file, "one line\n")
	mustStageScanned(t, s, file, "msg_1")

	recs, err := s.ScanRecords()
	if err != nil {
		t.Fatalf("ScanRecords: %v", err)
	}
	if !reflect.DeepEqual(recs[file].Resume, usage.Resume{}) {
		t.Errorf("Resume = %+v, want the zero Resume", recs[file].Resume)
	}
}

func TestAScanEntryWithoutAResumePointReadsAsResumingAtByteZero(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	scanPath := filepath.Join(stateDir, "scan.json")
	raw, err := json.Marshal(map[string]any{
		"version": 1,
		"files":   map[string]any{file: map[string]int64{"size": 12, "mtime_ns": 34}},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, scanPath, string(raw))

	recs, err := s.ScanRecords()
	if err != nil {
		t.Fatalf("ScanRecords: %v", err)
	}
	if want := (usagestate.ScanRecord{Stamp: usagestate.ScanStamp{Size: 12, ModTime: 34}}); !reflect.DeepEqual(recs[file], want) {
		t.Errorf("record = %+v, want %+v", recs[file], want)
	}

	other := transcript(t, tdir, "b.jsonl")
	res := mustStageScanned(t, s, other, "msg_1")
	if len(res.Quarantined) != 0 {
		t.Errorf("Quarantined = %v, want the scan file kept", res.Quarantined)
	}
	if got := mustStamps(t, s)[file]; got != (usagestate.ScanStamp{Size: 12, ModTime: 34}) {
		t.Errorf("stamp kept across a write = %+v, want the one on disk", got)
	}
}

func TestAStampKeepsTheFileIdentityAcrossAWrite(t *testing.T) {
	s, stateDir, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")
	writeFile(t, file, "one line\n")
	stamp := stampOf(t, file)
	if stamp.Ino == 0 {
		t.Fatalf("StampOf = %+v, want the file's inode", stamp)
	}

	if _, err := s.StageScanned(file, stamp, rows("msg_1")); err != nil {
		t.Fatalf("StageScanned: %v", err)
	}
	if got := mustStamps(t, s)[file]; got != stamp {
		t.Errorf("stamp read back = %+v, want %+v", got, stamp)
	}
	raw, err := os.ReadFile(filepath.Join(stateDir, "scan.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"ino"`) {
		t.Errorf("scan.json = %s, want the inode under ino", raw)
	}
}

func TestGrownFromAcceptsOnlyTheSameFileNoSmallerAndNoOlder(t *testing.T) {
	old := usagestate.ScanStamp{Size: 100, ModTime: 50, Dev: 1, Ino: 7}
	for _, tc := range []struct {
		name string
		now  usagestate.ScanStamp
		want bool
	}{
		{"unchanged", old, true},
		{"appended to", usagestate.ScanStamp{Size: 120, ModTime: 60, Dev: 1, Ino: 7}, true},
		{"another inode", usagestate.ScanStamp{Size: 100, ModTime: 60, Dev: 1, Ino: 8}, false},
		{"another device", usagestate.ScanStamp{Size: 100, ModTime: 60, Dev: 2, Ino: 7}, false},
		{"truncated", usagestate.ScanStamp{Size: 90, ModTime: 60, Dev: 1, Ino: 7}, false},
		{"modification time went back", usagestate.ScanStamp{Size: 120, ModTime: 40, Dev: 1, Ino: 7}, false},
	} {
		if got := tc.now.GrownFrom(old); got != tc.want {
			t.Errorf("%s: GrownFrom = %v, want %v", tc.name, got, tc.want)
		}
	}
	unknown := usagestate.ScanStamp{Size: 100, ModTime: 50}
	if (usagestate.ScanStamp{Size: 120, ModTime: 60, Dev: 1, Ino: 7}).GrownFrom(unknown) {
		t.Error("GrownFrom a stamp with no identity = true, want false so the file is parsed whole")
	}
}
