package usagestate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	scanFileName = "scan.json"

	// scanVersion is the `version` the scan document carries. A document with
	// any other version is unreadable, not guessed at.
	scanVersion = 1
)

// ScanStamp is a transcript's size and modification time as a flusher saw
// them before parsing it. A transcript whose stamp matches the one recorded
// for it has had every row handed off and is skipped without parsing.
// ScanStamp is comparable with ==.
type ScanStamp struct {
	Size int64
	// ModTime is the modification time in nanoseconds since the Unix epoch.
	ModTime int64
}

// StampOf returns the stamp of a transcript from its file info. A caller
// takes the stamp before parsing the transcript, so content appended while it
// parses changes the file after the stamp and the next scan parses it again.
func StampOf(fi fs.FileInfo) ScanStamp {
	return ScanStamp{Size: fi.Size(), ModTime: fi.ModTime().UnixNano()}
}

// scanDoc is the on-disk form:
//
//	{"version": 1, "files": {"<transcript path>": {"size": 123, "mtime_ns": 456}}}
type scanDoc struct {
	Version int                     `json:"version"`
	Files   map[string]scanEntryDoc `json:"files"`
}

type scanEntryDoc struct {
	Size    int64 `json:"size"`
	ModTime int64 `json:"mtime_ns"`
}

func parseScan(raw []byte) (map[string]ScanStamp, error) {
	var doc scanDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc.Version != scanVersion {
		return nil, fmt.Errorf("version %d, want %d", doc.Version, scanVersion)
	}
	out := make(map[string]ScanStamp, len(doc.Files))
	for path, e := range doc.Files {
		out[path] = ScanStamp(e)
	}
	return out, nil
}

// loadScan reads dir's scan stamps. A missing file is no stamps. A file that
// cannot be read or parsed, or carries another version, is moved aside to a
// quarantine name, returned as quarantined, and there are no stamps: every
// transcript is parsed again and the Ledger skips what it already holds. An
// error means the file could not even be moved aside.
func loadScan(dir string) (stamps map[string]ScanStamp, quarantined string, err error) {
	path := filepath.Join(dir, scanFileName)
	raw, err := os.ReadFile(path) // #nosec G304 -- agtk's own scan stamps in its state directory
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]ScanStamp{}, "", nil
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
	return map[string]ScanStamp{}, q, nil
}

// peekScan reads dir's scan stamps without moving a corrupt file aside: a
// missing or unparsable file reads as no stamps. Any other read failure is an
// error.
func peekScan(dir string) (map[string]ScanStamp, error) {
	path := filepath.Join(dir, scanFileName)
	raw, err := os.ReadFile(path) // #nosec G304 -- agtk's own scan stamps in its state directory
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]ScanStamp{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("usagestate: read %s: %w", path, err)
	}
	stamps, perr := parseScan(raw)
	if perr != nil {
		return map[string]ScanStamp{}, nil
	}
	return stamps, nil
}

// saveScan writes stamps to dir's scan file atomically. It touches no
// transcript: dropping the stamps of vanished transcripts is pruneScan's job,
// so a write costs one marshal and one rename however many stamps are held.
func saveScan(dir string, stamps map[string]ScanStamp) error {
	doc := scanDoc{Version: scanVersion, Files: make(map[string]scanEntryDoc, len(stamps))}
	for path, st := range stamps {
		doc.Files[path] = scanEntryDoc(st)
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

// recordScan sets fileKey's stamp in dir's scan file. A corrupt scan file is
// moved aside first and its name returned.
func recordScan(dir, fileKey string, stamp ScanStamp) (quarantined string, err error) {
	stamps, q, err := loadScan(dir)
	if err != nil {
		return "", err
	}
	stamps[fileKey] = stamp
	return q, saveScan(dir, stamps)
}

// ScanStamps returns the stamp recorded for each transcript whose rows were
// all handed off by StageScanned. It writes nothing: a corrupt scan file reads
// as no stamps and is left for the next StageScanned to move aside.
func (s *Store) ScanStamps() (stamps map[string]ScanStamp, err error) {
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
