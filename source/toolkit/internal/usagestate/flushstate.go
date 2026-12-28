package usagestate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const (
	flushFileName = "flush.json"

	// flushVersion is the `version` the flush document carries. A document
	// with any other version is unreadable, not guessed at.
	flushVersion = 1
)

// FlushState is when a flush to Destination last succeeded and when one last
// failed. A successful flush leaves no batch pending for that destination. A
// zero time means it has not happened.
type FlushState struct {
	// Destination is that of the Store that wrote the stamps, as in
	// Batch.Destination. The stamps say nothing of any other destination. It is
	// "" when the file names none.
	Destination string
	LastFlush   time.Time
	LastFailure time.Time
	// FailureReason is what the last failure reported, cut to a bound. The
	// caller removes any secret from it before recording it.
	FailureReason string
}

// flushDoc is the on-disk form:
//
//	{"version": 1, "destination": "...", "last_flush": "<RFC 3339>", "last_failure": "<RFC 3339>", "failure_reason": "..."}
//
// A time that has not happened is omitted, and so is an empty destination.
type flushDoc struct {
	Version       int        `json:"version"`
	Destination   string     `json:"destination,omitempty"`
	LastFlush     *time.Time `json:"last_flush,omitempty"`
	LastFailure   *time.Time `json:"last_failure,omitempty"`
	FailureReason string     `json:"failure_reason,omitempty"`
}

func parseFlush(raw []byte) (FlushState, error) {
	var doc flushDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return FlushState{}, err
	}
	if doc.Version != flushVersion {
		return FlushState{}, fmt.Errorf("version %d, want %d", doc.Version, flushVersion)
	}
	st := FlushState{Destination: doc.Destination}
	if doc.LastFlush != nil {
		st.LastFlush = *doc.LastFlush
	}
	if doc.LastFailure != nil {
		st.LastFailure = *doc.LastFailure
	}
	st.FailureReason = doc.FailureReason
	return st, nil
}

func (st FlushState) marshal() ([]byte, error) {
	doc := flushDoc{Version: flushVersion, Destination: st.Destination, FailureReason: st.FailureReason}
	if !st.LastFlush.IsZero() {
		t := st.LastFlush.UTC()
		doc.LastFlush = &t
	}
	if !st.LastFailure.IsZero() {
		t := st.LastFailure.UTC()
		doc.LastFailure = &t
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("usagestate: marshal flush state: %w", err)
	}
	return append(raw, '\n'), nil
}

// FlushState reads the flush stamps, whatever destination they are of, without
// taking the lock, so a caller can decide to return at once without waiting
// behind a running flush. The file is only ever replaced whole, so the read sees one complete version of it. A
// missing, unreadable or unparsable file reads as the zero FlushState: losing
// a stamp costs at most one flush that a stamp would have skipped, and an
// error here would stop the flush that moves the file aside. The error return
// is always nil.
func (s *Store) FlushState() (FlushState, error) {
	path := filepath.Join(s.dir, flushFileName)
	raw, err := os.ReadFile(path) // #nosec G304 -- agtk's own flush stamps in its state directory
	if err != nil {
		return FlushState{}, nil
	}
	st, perr := parseFlush(raw)
	if perr != nil {
		return FlushState{}, nil
	}
	return st, nil
}

// RecordFlush stamps at as the last successful flush, whatever the Outbox
// holds. The destination's last failure is kept.
func (s *Store) RecordFlush(at time.Time) error {
	return s.updateFlush(func(st *FlushState) { st.LastFlush = at })
}

// RecordFlushIfDrained stamps at as the last flush only when the Outbox holds
// no batch bound to the Store's destination, the batches PendingHere returns,
// and reports whether it did. A batch bound to another destination is not this
// Store's to send, so it does not hold the stamp back. The Outbox is read under
// the same lock the stamp is written under, so a batch staged while a delivery
// was sending its snapshot of the Outbox leaves no stamp. A corrupt batch is skipped and left in place, as Pending moves it aside.
func (s *Store) RecordFlushIfDrained(at time.Time) (bool, error) {
	drained := false
	err := s.updateFlushIf(func(st *FlushState) (bool, error) {
		var write bool
		ob, _, err := s.cache.readOutbox(s.dir, false, false)
		if err != nil {
			return write, err
		}
		if slices.ContainsFunc(ob.batches, func(b Batch) bool { return b.Destination == s.dest }) {
			return write, nil
		}
		st.LastFlush = at
		drained = true
		return true, nil
	})
	return drained, err
}

// RecordFailure stamps at as the last failed flush, with reason cut to a
// bound. The destination's last successful flush is kept.
func (s *Store) RecordFailure(at time.Time, reason string) error {
	return s.updateFlush(func(st *FlushState) {
		st.LastFailure = at
		st.FailureReason = clip(reason)
	})
}

// updateFlush applies change to the flush stamps under the lock and replaces
// the file atomically. The stamps start from zero when the file's are not of
// the Store's destination, and when the file is corrupt, which is first moved
// aside to a quarantine name.
func (s *Store) updateFlush(change func(*FlushState)) error {
	return s.updateFlushIf(func(st *FlushState) (bool, error) {
		change(st)
		return true, nil
	})
}

// updateFlushIf is updateFlush with a change that may decline: when change
// reports false or an error, the file is left as it was, apart from a corrupt
// one already moved aside.
func (s *Store) updateFlushIf(change func(*FlushState) (bool, error)) (err error) {
	lk, err := acquire(s.dir)
	if err != nil {
		return err
	}
	defer func() {
		if rerr := lk.release(); rerr != nil && err == nil {
			err = fmt.Errorf("usagestate: release lock: %w", rerr)
		}
	}()
	path := filepath.Join(s.dir, flushFileName)
	var st FlushState
	raw, err := os.ReadFile(path) // #nosec G304 -- agtk's own flush stamps in its state directory
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err == nil:
		if st, err = parseFlush(raw); err != nil {
			st = FlushState{}
			if _, err := quarantine(path); err != nil {
				return err
			}
		}
	default:
		if _, err := quarantine(path); err != nil {
			return err
		}
	}
	if st.Destination != s.dest {
		st = FlushState{Destination: s.dest}
	}
	write, err := change(&st)
	if err != nil || !write {
		return err
	}
	data, err := st.marshal()
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, data)
}
