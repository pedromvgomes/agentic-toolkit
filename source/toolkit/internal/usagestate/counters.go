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
	countersFileName = "counters.json"

	// countersVersion is the `version` the counters document carries. A
	// document with any other version is unreadable, not guessed at.
	countersVersion = 1
)

// Counters are the events the Collector let go or set aside, counted since
// the state directory was created. They are kept beside the Outbox so a
// restart does not lose them.
type Counters struct {
	// UnregisteredDrops are events of a session that never registered.
	UnregisteredDrops int64 `json:"unregistered_drops"`
	// OverflowDrops are rows let go because the Outbox was full.
	OverflowDrops int64 `json:"overflow_drops"`
	// IgnoredEvents are events the Collector does not read, and those without
	// the ids it needs to place them.
	IgnoredEvents int64 `json:"ignored_events"`
	// RejectedRows are rows Ingest acknowledged without storing.
	RejectedRows int64 `json:"rejected_rows"`
	// LostRows are rows neither held in the Outbox nor answered by ingest: those
	// of a send that failed at a bound of 0, and those held for a started
	// session that could not be staged.
	LostRows int64 `json:"lost_rows"`
}

// countersDoc is the on-disk form: {"version": 1, "unregistered_drops": n, ...}.
type countersDoc struct {
	Version int `json:"version"`
	Counters
}

// AddCounters adds each field of delta to the stored counters under the lock,
// so concurrent callers in this process or any other lose no increment. A
// corrupt file is moved aside and the counters start from zero.
func (s *Store) AddCounters(delta Counters) (err error) {
	lk, err := acquire(s.dir)
	if err != nil {
		return err
	}
	defer func() {
		if rerr := lk.release(); rerr != nil && err == nil {
			err = fmt.Errorf("usagestate: release lock: %w", rerr)
		}
	}()
	c, err := readCounters(s.dir)
	if err != nil {
		return err
	}
	c.UnregisteredDrops += delta.UnregisteredDrops
	c.OverflowDrops += delta.OverflowDrops
	c.IgnoredEvents += delta.IgnoredEvents
	c.RejectedRows += delta.RejectedRows
	c.LostRows += delta.LostRows
	// A document of integers always marshals.
	raw, _ := json.MarshalIndent(countersDoc{Version: countersVersion, Counters: c}, "", "  ")
	return WriteFileAtomic(filepath.Join(s.dir, countersFileName), append(raw, '\n'))
}

// readCounters reads the counters; the caller holds the lock. A missing file
// reads as zero, and a corrupt one is moved aside and reads as zero.
func readCounters(dir string) (Counters, error) {
	path := filepath.Join(dir, countersFileName)
	raw, err := os.ReadFile(path) // #nosec G304 -- agtk's own counters in its state directory
	if errors.Is(err, fs.ErrNotExist) {
		return Counters{}, nil
	}
	if err == nil {
		if c, ok := parseCounters(raw); ok {
			return c, nil
		}
	}
	if _, err := quarantine(path); err != nil {
		return Counters{}, err
	}
	return Counters{}, nil
}

// parseCounters decodes a counters document, reporting false for one that does
// not parse.
func parseCounters(raw []byte) (Counters, bool) {
	var doc countersDoc
	if json.Unmarshal(raw, &doc) != nil || doc.Version != countersVersion {
		return Counters{}, false
	}
	return doc.Counters, true
}
