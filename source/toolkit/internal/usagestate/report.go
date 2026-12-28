//go:build unix

package usagestate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Report is the state directory as ReadReport found it.
type Report struct {
	// Counters are the Collector's counters.
	Counters Counters
	// Flush holds the flush stamps. Its FailureReason is text from the file, so
	// a caller that prints it makes it safe for a terminal first.
	Flush FlushState
	// PendingBatches, PendingRows and PendingBytes describe the Outbox, counted
	// as Stats counts them.
	PendingBatches int
	PendingRows    int
	PendingBytes   int64
	// PendingByDestination counts the pending rows by Batch.Destination. It is
	// nil when no batch is pending.
	PendingByDestination map[string]int
	// Sessions are those last seen less than SessionIdle ago, by id, whatever
	// destination each is bound to. Their text comes from the file too.
	Sessions map[string]Session
	// Unreadable holds the path of every state file that cannot be read or does
	// not parse. What such a file would have said is zero in the Report.
	Unreadable []string
	// Quarantined holds the path of every corrupt state or batch file that was
	// moved aside. Nothing sends or deletes such a file.
	Quarantined []string
}

// ReadReport describes the state in dir, as of now, without changing it: it
// takes no lock, creates nothing and moves nothing aside, so it never waits for
// the Collector and leaves a corrupt file where the Collector will find it. A
// missing dir is an empty state. A dir that cannot be read, or that the
// Collector would refuse to use (see EnsureDir), is an error, and so is such an
// Outbox directory.
//
// With no lock the files are read one after another, so a Report taken while
// the state is being written is not one instant of it. A batch delivered while
// it is read is left out.
func ReadReport(dir string, now time.Time) (Report, error) {
	var rep Report
	fi, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return rep, nil
	}
	if err != nil {
		return Report{}, fmt.Errorf("usagestate: stat %s: %w", dir, err)
	}
	if err := checkDir(dir, fi); err != nil {
		return Report{}, err
	}
	// Without this, a directory that cannot be listed reads as one with no
	// files in it.
	if _, err := os.ReadDir(dir); err != nil {
		return Report{}, fmt.Errorf("usagestate: read %s: %w", dir, err)
	}

	rep.read(dir, countersFileName, func(raw []byte) (ok bool) {
		rep.Counters, ok = parseCounters(raw)
		return ok
	})
	rep.read(dir, flushFileName, func(raw []byte) bool {
		st, err := parseFlush(raw)
		rep.Flush = st
		return err == nil
	})
	rep.read(dir, sessionsFileName, func(raw []byte) bool {
		m, ok := parseSessions(raw)
		for id, sess := range m {
			if now.Sub(sess.LastSeen) >= SessionIdle {
				delete(m, id)
			}
		}
		rep.Sessions = m
		return ok
	})

	ob, corrupt, err := readOutbox(dir, false, false)
	if err != nil {
		return Report{}, err
	}
	rep.PendingBatches = len(ob.batches)
	rep.PendingRows = len(ob.pending)
	rep.PendingBytes = ob.bytes
	for _, b := range ob.batches {
		if rep.PendingByDestination == nil {
			rep.PendingByDestination = map[string]int{}
		}
		rep.PendingByDestination[b.Destination] += len(b.requestIDs)
	}
	rep.Unreadable = append(rep.Unreadable, corrupt...)
	// Listed after the Outbox is read, so a batch moved aside in between is
	// still named.
	if rep.Quarantined, err = quarantinedFiles(dir); err != nil {
		return Report{}, err
	}
	return rep, nil
}

// read gives parse the content of the state file name in dir, and lists the
// file as unreadable when it cannot be read or parse reports false. A missing
// file is neither.
func (r *Report) read(dir, name string, parse func(raw []byte) bool) {
	path := filepath.Join(dir, name)
	raw, err := os.ReadFile(path) // #nosec G304 -- agtk's own state file in its state directory
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil || !parse(raw) {
		r.Unreadable = append(r.Unreadable, path)
	}
}
