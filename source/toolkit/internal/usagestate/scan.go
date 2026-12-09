package usagestate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
)

const (
	scanFileName = "scan.json"

	// scanVersion is the `version` the scan document carries. A document with
	// any other version is unreadable, not guessed at.
	scanVersion = 1
)

// ScanStamp is a transcript's size, modification time and file identity as a
// flusher saw them before parsing it. A transcript whose stamp matches the one
// recorded for it has had every row handed off and is skipped without parsing.
// ScanStamp is comparable with ==.
type ScanStamp struct {
	Size int64
	// ModTime is the modification time in nanoseconds since the Unix epoch.
	ModTime int64
	// Dev and Ino are the device and inode of the file. An Ino of zero is an
	// unknown identity, which no file on disk has.
	Dev uint64
	Ino uint64
}

// StampOf returns the stamp of a transcript from its file info. A caller
// takes the stamp before parsing the transcript, so content appended while it
// parses changes the file after the stamp and the next scan parses it again.
func StampOf(fi fs.FileInfo) ScanStamp {
	dev, ino := fileID(fi)
	return ScanStamp{Size: fi.Size(), ModTime: fi.ModTime().UnixNano(), Dev: dev, Ino: ino}
}

// GrownFrom reports whether a transcript stamped s may be the transcript
// stamped old grown only by appending, so a parse of it may start at the
// resume point recorded beside old: both identities are known and equal, s is
// no smaller than old, and its modification time is not earlier.
//
// A file replaced by another, including by writing a temporary file and
// renaming it over the transcript, has a new inode and fails. A record with no
// identity fails, so the file is parsed whole once and its identity recorded
// with the result. What passes is a file written in place under the same inode
// whose modification time did not go back; usage.ParseFileFrom then checks
// the bytes at each end of the resumed prefix, and an in-place edit to the
// middle of that prefix which keeps its length is not detected.
func (s ScanStamp) GrownFrom(old ScanStamp) bool {
	return old.Ino != 0 && s.Dev == old.Dev && s.Ino == old.Ino &&
		s.Size >= old.Size && s.ModTime >= old.ModTime
}

// ScanRecord is what is recorded for a transcript whose rows were all handed
// off: its stamp, and where a parse of the transcript as it grows may resume.
type ScanRecord struct {
	Stamp  ScanStamp
	Resume usage.Resume
}

// scanDoc is the on-disk form:
//
//	{"version": 1, "files": {"<transcript path>": {"size": 123, "mtime_ns": 456,
//	  "dev": 16777232, "ino": 789, "resume_offset": 100, "resume_digest": "<hex>",
//	  "resume_stopped_ids": ["<id>"]}}}
//
// An entry without resume_offset resumes at byte zero, a full parse. An entry
// without ino has an unknown identity: its stamp matches no file on disk, and
// ScanStamp.GrownFrom refuses it, so the transcript is parsed whole once. An
// entry without resume_stopped_ids resumes with no message counted as stopped
// before its resume point.
type scanDoc struct {
	Version int                     `json:"version"`
	Files   map[string]scanEntryDoc `json:"files"`
}

type scanEntryDoc struct {
	Size         int64    `json:"size"`
	ModTime      int64    `json:"mtime_ns"`
	Dev          uint64   `json:"dev,omitempty"`
	Ino          uint64   `json:"ino,omitempty"`
	ResumeOffset int64    `json:"resume_offset,omitempty"`
	ResumeDigest string   `json:"resume_digest,omitempty"`
	StoppedIDs   []string `json:"resume_stopped_ids,omitempty"`
}

func parseScan(raw []byte) (map[string]ScanRecord, error) {
	var doc scanDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc.Version != scanVersion {
		return nil, fmt.Errorf("version %d, want %d", doc.Version, scanVersion)
	}
	out := make(map[string]ScanRecord, len(doc.Files))
	for path, e := range doc.Files {
		rec := ScanRecord{Stamp: ScanStamp{Size: e.Size, ModTime: e.ModTime, Dev: e.Dev, Ino: e.Ino}}
		if e.ResumeOffset > 0 {
			rec.Resume = usage.Resume{Offset: e.ResumeOffset, Digest: e.ResumeDigest, StoppedIDs: e.StoppedIDs}
		}
		out[path] = rec
	}
	return out, nil
}

// loadScan reads dir's scan stamps. A missing file is no stamps. A file that
// cannot be read or parsed, or carries another version, is moved aside to a
// quarantine name, returned as quarantined, and there are no stamps: every
// transcript is parsed again and the Ledger skips what it already holds. An
// error means the file could not even be moved aside.
func loadScan(dir string) (stamps map[string]ScanRecord, quarantined string, err error) {
	path := filepath.Join(dir, scanFileName)
	raw, err := os.ReadFile(path) // #nosec G304 -- agtk's own scan stamps in its state directory
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]ScanRecord{}, "", nil
	}
	if err == nil {
		if stamps, perr := parseScan(raw); perr == nil {
			return stamps, "", nil
		}
	}
	q, qerr := quarantine(path)
	if qerr != nil {
		return nil, "", qerr
	}
	return map[string]ScanRecord{}, q, nil
}

// peekScan reads dir's scan stamps without moving a corrupt file aside: a
// missing, unreadable or unparsable file reads as no stamps: an error here
// would stop the run that moves the file aside.
func peekScan(dir string) (map[string]ScanRecord, error) {
	path := filepath.Join(dir, scanFileName)
	raw, err := os.ReadFile(path) // #nosec G304 -- agtk's own scan stamps in its state directory
	if err != nil {
		return map[string]ScanRecord{}, nil
	}
	stamps, perr := parseScan(raw)
	if perr != nil {
		return map[string]ScanRecord{}, nil
	}
	return stamps, nil
}

// saveScan writes stamps to dir's scan file atomically. It touches no
// transcript: dropping the stamps of vanished transcripts is pruneScan's job,
// so a write costs one marshal and one rename however many stamps are held.
func saveScan(dir string, stamps map[string]ScanRecord) error {
	doc := scanDoc{Version: scanVersion, Files: make(map[string]scanEntryDoc, len(stamps))}
	for path, rec := range stamps {
		doc.Files[path] = scanEntryDoc{
			Size:         rec.Stamp.Size,
			ModTime:      rec.Stamp.ModTime,
			Dev:          rec.Stamp.Dev,
			Ino:          rec.Stamp.Ino,
			ResumeOffset: rec.Resume.Offset,
			ResumeDigest: rec.Resume.Digest,
			StoppedIDs:   rec.Resume.StoppedIDs,
		}
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("usagestate: marshal scan stamps: %w", err)
	}
	return writeFileAtomic(filepath.Join(dir, scanFileName), append(raw, '\n'))
}

// pruneScan drops the stamp of every transcript that no longer exists and
// rewrites the scan file only when something was dropped. It returns how many
// stamps it dropped and the name a corrupt scan file was moved aside to.
func pruneScan(dir string) (dropped int, quarantined string, err error) {
	stamps, q, err := loadScan(dir)
	if err != nil {
		return 0, "", err
	}
	for path := range stamps {
		if _, serr := os.Stat(path); errors.Is(serr, fs.ErrNotExist) {
			delete(stamps, path)
			dropped++
		}
	}
	if dropped == 0 {
		return 0, q, nil
	}
	return dropped, q, saveScan(dir, stamps)
}

// recordScans sets the record of every transcript in recs in dir's scan file,
// reading and writing the file once however many records it sets. A corrupt
// scan file is moved aside first and its name returned.
func recordScans(dir string, recs map[string]ScanRecord) (quarantined string, err error) {
	stamps, q, err := loadScan(dir)
	if err != nil {
		return "", err
	}
	for fileKey, rec := range recs {
		stamps[fileKey] = rec
	}
	return q, saveScan(dir, stamps)
}

// ScanStamps returns the stamp recorded for each transcript whose rows were
// all handed off by StageScanned. It writes nothing: a corrupt scan file reads
// as no stamps and is left for the next StageScanned to move aside.
func (s *Store) ScanStamps() (map[string]ScanStamp, error) {
	recs, err := s.ScanRecords()
	if err != nil {
		return nil, err
	}
	stamps := make(map[string]ScanStamp, len(recs))
	for path, rec := range recs {
		stamps[path] = rec.Stamp
	}
	return stamps, nil
}

// ScanRecords is ScanStamps with each transcript's resume point beside its
// stamp.
func (s *Store) ScanRecords() (recs map[string]ScanRecord, err error) {
	lk, err := acquire(s.dir)
	if err != nil {
		return nil, err
	}
	defer func() {
		if rerr := lk.release(); rerr != nil && err == nil {
			err = fmt.Errorf("usagestate: release lock: %w", rerr)
		}
	}()
	return peekScan(s.dir)
}

// PruneScanStamps drops the stamp of every transcript that no longer exists
// and returns how many it dropped. StageScanned never stats a transcript, so
// stamps of deleted transcripts stay until a caller runs this pass, once per
// run.
func (s *Store) PruneScanStamps() (dropped int, err error) {
	lk, err := acquire(s.dir)
	if err != nil {
		return 0, err
	}
	defer func() {
		if rerr := lk.release(); rerr != nil && err == nil {
			err = fmt.Errorf("usagestate: release lock: %w", rerr)
		}
	}()
	dropped, _, err = pruneScan(s.dir)
	return dropped, err
}
