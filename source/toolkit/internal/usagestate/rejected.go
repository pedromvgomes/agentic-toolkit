//go:build unix

package usagestate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	rejectedLogName = "rejected.log"
	hookLogName     = "hook.log"

	// logLockName is the flock target serialising appends to, and rotation
	// of, both logs. It is separate from the usage lock so a hook that finds
	// the usage lock held can still log that it skipped.
	logLockName = "log.lock"

	// logLimit bounds each log. An append that would take a non-empty log
	// past it first renames the log to its one rotated generation, <name>.1,
	// replacing the generation before, so a log never holds more than
	// logLimit bytes of entries smaller than it and the pair never more than
	// twice that.
	logLimit = 256 << 10

	// rotatedSuffix ends the name of a log's rotated generation.
	rotatedSuffix = ".1"

	// maxLogText bounds a hook message and a rejection reason. Longer text is
	// cut on a rune boundary.
	maxLogText = 4 << 10

	// maxLogID bounds a rejected row's session and message identifiers. A
	// longer one is cut and ends in a hash of the whole, so it can still be
	// correlated.
	maxLogID = 256
)

// Rejected is a row Ingest acknowledged without storing: re-sending it cannot
// succeed, so it is logged rather than retried.
type Rejected struct {
	SessionID string
	MessageID string
	Reason    string
}

// rejectedEntry is one line of rejected.log.
type rejectedEntry struct {
	At        string `json:"at"`
	Batch     string `json:"batch"`
	SessionID string `json:"session_id"`
	MessageID string `json:"message_id"`
	Reason    string `json:"reason"`
}

// AckRejected removes b from the Outbox once Ingest has answered every row of
// it, and appends one JSON line per rejected row to rejected.log. The rows are
// logged before b is removed, both under the lock, so a crash between the two
// leaves b pending and its rejects logged again by the next flush: a reject
// can appear twice in the log, never not at all. When b is already gone, or a
// later batch holds its number, nothing is logged and nothing removed, so two
// flushers answering the same batch log its rejects once.
func (s *Store) AckRejected(b Batch, rejected []Rejected) (err error) {
	lk, err := acquire(s.dir)
	if err != nil {
		return err
	}
	defer func() {
		if rerr := lk.release(); rerr != nil && err == nil {
			err = fmt.Errorf("usagestate: release lock: %w", rerr)
		}
	}()
	if len(rejected) > 0 {
		present, err := batchPresent(s.dir, b)
		if err != nil {
			return err
		}
		if !present {
			return nil
		}
		at := time.Now().UTC().Format(time.RFC3339)
		entries := make([][]byte, 0, len(rejected))
		for _, r := range rejected {
			raw, err := json.Marshal(rejectedEntry{At: at, Batch: b.ID, SessionID: clipID(r.SessionID), MessageID: clipID(r.MessageID), Reason: clip(r.Reason)})
			if err != nil {
				return fmt.Errorf("usagestate: marshal rejected row: %w", err)
			}
			entries = append(entries, append(raw, '\n'))
		}
		if err := appendLog(s.dir, rejectedLogName, entries); err != nil {
			return err
		}
		if s.hooks.AfterRejectLog != nil {
			if err := s.hooks.AfterRejectLog(); err != nil {
				return fmt.Errorf("usagestate: after reject log: %w", err)
			}
		}
	}
	return removeBatch(s.dir, b)
}

// batchPresent reports whether dir's Outbox still holds b under its number. A
// file under that number that does not parse is not b.
func batchPresent(dir string, b Batch) (bool, error) {
	path := filepath.Join(outboxDir(dir), batchFileName(b.Number))
	raw, err := os.ReadFile(path) // #nosec G304 -- agtk's own batch file in its state directory
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("usagestate: read %s: %w", path, err)
	}
	on, perr := parseBatch(b.Number, raw, false)
	return perr == nil && on.ID == b.ID, nil
}

// LogHook appends one line, a UTC timestamp and msg, to hook.log. It does not
// take the usage lock, so a hook that found the lock held can still say so.
// Newlines in msg become spaces, keeping one entry to a line.
func (s *Store) LogHook(msg string) error {
	msg = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(clip(msg))
	line := time.Now().UTC().Format(time.RFC3339) + " " + msg + "\n"
	return appendLog(s.dir, hookLogName, [][]byte{[]byte(line)})
}

// clip cuts text to maxLogText bytes on a rune boundary.
func clip(text string) string {
	if len(text) <= maxLogText {
		return text
	}
	cut := maxLogText
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// clipID bounds an identifier to maxLogID bytes. A longer one keeps a prefix
// and ends in "~" and 16 hex digits of its SHA-256, so two long identifiers
// that share a prefix still differ.
func clipID(id string) string {
	if len(id) <= maxLogID {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	suffix := "~" + hex.EncodeToString(sum[:8])
	cut := maxLogID - len(suffix)
	for cut > 0 && !utf8.RuneStart(id[cut]) {
		cut--
	}
	return id[:cut] + suffix
}

// appendLog appends each entry to dir's log name under the log lock, rotating
// the log first whenever an entry would take a non-empty log past logLimit. A
// log whose last line was cut short by a crash is ended with a newline before
// the first entry, so the torn line never runs into a whole one. An entry
// longer than logLimit is not written: no entry can take a log past its bound.
func appendLog(dir, name string, entries [][]byte) (err error) {
	if err := ensureDir(dir); err != nil {
		return err
	}
	lk, err := acquireLog(dir)
	if err != nil {
		return err
	}
	defer func() {
		if rerr := lk.Close(); rerr != nil && err == nil {
			err = fmt.Errorf("usagestate: release log lock: %w", rerr)
		}
	}()

	path := filepath.Join(dir, name)
	f, size, err := openLog(path)
	if err != nil {
		return err
	}
	defer func() {
		if f == nil {
			return
		}
		if cerr := f.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("usagestate: close %s: %w", path, cerr)
		}
	}()
	for _, e := range entries {
		if len(e) > logLimit {
			continue
		}
		if size > 0 && size+int64(len(e)) > logLimit {
			if err := f.Close(); err != nil {
				return fmt.Errorf("usagestate: close %s: %w", path, err)
			}
			if err := os.Rename(path, path+rotatedSuffix); err != nil {
				f = nil
				return fmt.Errorf("usagestate: rotate %s: %w", path, err)
			}
			f, size, err = openLog(path)
			if err != nil {
				f = nil
				return err
			}
		}
		n, err := f.Write(e)
		size += int64(n)
		if err != nil {
			return fmt.Errorf("usagestate: write %s: %w", path, err)
		}
	}
	return nil
}

// openLog opens path for appending, creating it owner-only when absent, and
// returns it with its size. A non-empty log that does not end in a newline is
// given one first. A symlink at path is refused rather than followed, so the
// entries cannot be redirected into another file.
func openLog(path string) (*os.File, int64, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND|syscall.O_NOFOLLOW, fileMode) // #nosec G304 -- agtk's own log in its state directory
	if err != nil {
		return nil, 0, fmt.Errorf("usagestate: open %s: %w", path, err)
	}
	fail := func(err error) (*os.File, int64, error) {
		_ = f.Close()
		return nil, 0, fmt.Errorf("usagestate: open %s: %w", path, err)
	}
	fi, err := f.Stat()
	if err != nil {
		return fail(err)
	}
	if !fi.Mode().IsRegular() {
		return fail(errors.New("not a regular file"))
	}
	size := fi.Size()
	if size == 0 {
		return f, 0, nil
	}
	last := make([]byte, 1)
	if _, err := f.ReadAt(last, size-1); err != nil && !errors.Is(err, io.EOF) {
		return fail(err)
	}
	if last[0] != '\n' {
		n, err := f.Write([]byte{'\n'})
		size += int64(n)
		if err != nil {
			return fail(err)
		}
	}
	return f, size, nil
}

// acquireLog takes the exclusive log lock in dir, retrying a non-blocking
// flock until lockWait has passed, then returns ErrBusy. Closing the returned
// file releases it. A symlink at the lock's path is refused rather than
// followed.
func acquireLog(dir string) (*os.File, error) {
	path := filepath.Join(dir, logLockName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, fileMode) // #nosec G304 -- agtk's own lock file in its state directory
	if err != nil {
		return nil, fmt.Errorf("usagestate: open %s: %w", path, err)
	}
	deadline := time.Now().Add(lockWait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) // #nosec G115 -- a file descriptor fits an int
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, fmt.Errorf("usagestate: lock %s: %w", path, err)
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return nil, ErrBusy
		}
		time.Sleep(lockPoll)
	}
}
