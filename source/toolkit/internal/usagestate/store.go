package usagestate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
)

// Hooks is a test seam: it lets a test interrupt a Store between the steps of
// an operation. Production callers use Open, which sets none.
type Hooks struct {
	// AfterBatchWrite runs in Stage once the batch file is written and before
	// the Ledger is. A non-nil error makes Stage return it there, leaving the
	// rows in the Outbox but not the Ledger, as a crash between the two would.
	AfterBatchWrite func() error
	// AfterRejectLog runs in AckRejected once the rejected rows are logged and
	// before the batch is removed. A non-nil error makes AckRejected return it
	// there, leaving the batch pending with its rejects already logged.
	AfterRejectLog func() error
}

// Store is the Ledger and Outbox in one state directory. Every method but
// FlushState and LogHook takes the directory's lock for its whole duration, so
// concurrent callers in this process or any other see each operation whole.
type Store struct {
	dir   string
	hooks Hooks
	// dest is the destination every batch this Store stages is bound to; ""
	// stages unbound batches.
	dest string
}

// Open returns the Store in dir, creating dir when absent. dir is usually
// what Dir returns.
func Open(dir string) (*Store, error) {
	return OpenWith(dir, Hooks{})
}

// OpenWith is Open with hooks set. See Hooks.
func OpenWith(dir string, h Hooks) (*Store, error) {
	if err := ensureDir(dir); err != nil {
		return nil, err
	}
	return &Store{dir: dir, hooks: h}, nil
}

// WithDestination returns a Store over the same directory that binds every
// batch it stages to dest, the destination the rows are to be sent to (see
// Batch.Destination). dest must name no secret. The Store it is called on is
// unchanged and stages unbound batches when it was given no destination.
func (s *Store) WithDestination(dest string) *Store {
	c := *s
	c.dest = dest
	return &c
}

// StageResult says what one Stage call did. It is populated whenever Stage
// got as far as reading the state, including when it returns an error beside
// it.
type StageResult struct {
	// Batch is the number of the batch Stage wrote, 0 when it wrote none.
	Batch int
	// Staged is how many rows the batch holds.
	Staged int
	// Skipped is how many rows were already recorded in the Ledger, already
	// pending in the Outbox, or repeated a message id earlier in the input.
	Skipped int
	// Deferred is how many new rows did not fit in the Outbox. They are in
	// neither the Ledger nor the Outbox, so a later Stage offers them again.
	Deferred int
	// Rejected is how many rows were too large for a batch of their own to
	// fit an empty Outbox. Each is logged to rejected.log and recorded in the
	// Ledger, so it is never offered again.
	Rejected int
	// Pruned is how many Ledger entries were dropped because their transcript
	// no longer exists.
	Pruned int
	// Quarantined names the corrupt files this call moved aside.
	Quarantined []string
}

// Stage records rows, all read from the transcript fileKey, as handed off:
// every row whose message id is neither in the Ledger nor pending in the
// Outbox is written to a new Outbox batch, and the Ledger then records those
// ids. The batch is always written before the Ledger, so a crash between the
// two leaves rows pending but unrecorded, and the next Stage skips them
// because they are pending. Rows found pending but unrecorded are recorded in
// the Ledger by that next Stage.
//
// When nothing is new, no batch is written. A row whose batch alone would
// exceed the Outbox's bound even when the Outbox is empty can never be staged:
// it is logged to rejected.log, recorded in the Ledger, and the rows after it
// are staged as if it were absent. When the Outbox cannot take every other new
// row within its bound, Stage stages the longest prefix that fits, records
// exactly those, and returns ErrOutboxFull beside a result saying so.
//
// Stage also drops Ledger entries whose transcript no longer exists.
func (s *Store) Stage(fileKey string, rows []usage.Row) (StageResult, error) {
	return s.stageFiles(context.Background(), []ScannedFile{{FileKey: fileKey, Rows: rows}}, false)
}

// StageScanned is Stage for rows parsed from fileKey when it had stamp, and
// records stamp for fileKey once every row is in the Ledger, so a later scan
// that finds the transcript unchanged skips it. The stamp is written after the
// Ledger and only when Stage succeeds whole: a crash, an error or a full
// Outbox leaves the earlier stamp, and the next scan parses the transcript
// again. It never stats a transcript, so stamps of deleted transcripts stay
// until PruneScanStamps runs.
func (s *Store) StageScanned(fileKey string, stamp ScanStamp, rows []usage.Row) (StageResult, error) {
	return s.StageScannedSession(context.Background(), []ScannedFile{{FileKey: fileKey, Stamp: stamp, Rows: rows}})
}

// StageScannedFrom is StageScanned that also records resume, where the next
// parse of fileKey may start, beside stamp. rows must hold every row the
// transcript's lines before resume.Offset complete, apart from those already
// in the Ledger: a later parse that starts there never sees those lines again.
func (s *Store) StageScannedFrom(fileKey string, stamp ScanStamp, resume usage.Resume, rows []usage.Row) (StageResult, error) {
	return s.StageScannedSession(context.Background(), []ScannedFile{{FileKey: fileKey, Stamp: stamp, Resume: resume, Rows: rows}})
}

// ScannedFile is one transcript handed to StageScannedSession: the rows parsed
// from FileKey when it had Stamp, and Resume, where its next parse may start.
// Rows must hold every row the transcript's lines before Resume.Offset
// complete, apart from those already in the Ledger.
type ScannedFile struct {
	FileKey string
	Stamp   ScanStamp
	Resume  usage.Resume
	Rows    []usage.Row
}

// StageScannedSession is StageScannedFrom for several transcripts under one
// lock: the Ledger, the Outbox and the scan stamps are each read once, every
// file's rows are staged in order, each to a batch of its own, and the Ledger
// and then the scan stamps are each written once at the end. The result sums
// the files' counts; Batch is the last batch written.
//
// A file's stamp is recorded only when every one of its rows is in the
// Ledger. Staging stops at the first file the Outbox cannot take whole, at
// the first error, and when ctx ends between files; the Ledger and then the
// stamps of the files before it are still written, and the error
// (ErrOutboxFull for a full Outbox) is returned. The file it stopped at and
// those after it keep their earlier stamps, so the next scan parses them
// again, and a crash between the Ledger write and the stamp write only makes
// that parse offer rows the Ledger already skips.
func (s *Store) StageScannedSession(ctx context.Context, files []ScannedFile) (StageResult, error) {
	return s.stageFiles(ctx, files, true)
}

func (s *Store) stageFiles(ctx context.Context, files []ScannedFile, stamp bool) (res StageResult, err error) {
	lk, err := acquire(s.dir)
	if err != nil {
		return res, err
	}
	defer func() {
		if rerr := lk.release(); rerr != nil && err == nil { // [lydite:exclude_from_mutation][the operator matters only when closing the lock descriptor fails, which needs fault injection to provoke]
			err = fmt.Errorf("usagestate: release lock: %w", rerr)
		}
	}()

	led, q, err := loadLedger(s.dir)
	if err != nil {
		return res, err
	}
	if q != "" {
		res.Quarantined = append(res.Quarantined, q)
	}
	ob, qs, err := readOutbox(s.dir, true, false)
	res.Quarantined = append(res.Quarantined, qs...)
	if err != nil {
		return res, err
	}

	res.Pruned = led.pruneMissing()
	changed := res.Pruned > 0

	var done []ScannedFile
	var stop error
	for _, f := range files {
		if stop = ctx.Err(); stop != nil {
			break
		}
		recorded, full, err := s.stageFile(f.FileKey, f.Rows, led, ob, &res)
		changed = changed || recorded
		if err != nil {
			stop = err
			break
		}
		if full {
			stop = ErrOutboxFull
			break
		}
		done = append(done, f)
	}

	if changed {
		if err := saveLedger(s.dir, led); err != nil {
			return res, err
		}
	}
	if stamp && len(done) > 0 {
		recs := make(map[string]ScanRecord, len(done))
		for _, f := range done {
			recs[f.FileKey] = ScanRecord{Stamp: f.Stamp, Resume: f.Resume}
		}
		q, err := recordScans(s.dir, recs)
		if q != "" {
			res.Quarantined = append(res.Quarantined, q)
		}
		if err != nil {
			return res, err
		}
	}
	return res, stop
}

// stageFile stages rows, all read from the transcript fileKey, against led and
// ob in memory, adding its counts to res. It writes the file's batch and logs
// its oversize rows, but saves neither the Ledger nor anything else: ob gains
// the batch once it is written, and led gains the file's ids only when the
// file's step returns no error, so an error leaves led as it was before the
// file. recorded says whether led gained any id; full says the Outbox could
// not take every new row, and led then records exactly the staged prefix.
func (s *Store) stageFile(fileKey string, rows []usage.Row, led *ledger, ob *outbox, res *StageResult) (recorded, full bool, err error) {
	var record []string
	var keys []Key
	var fresh []usage.Row
	seen := map[string]struct{}{}
	for _, r := range rows {
		k := Key{FileKey: fileKey, MessageID: r.MessageID}
		if _, dup := seen[k.MessageID]; dup {
			res.Skipped++
			continue
		}
		seen[k.MessageID] = struct{}{}
		if led.has(fileKey, k.MessageID) {
			res.Skipped++
			continue
		}
		if _, ok := ob.pending[k]; ok {
			record = append(record, k.MessageID)
			res.Skipped++
			continue
		}
		keys = append(keys, k)
		fresh = append(fresh, r)
	}

	if len(fresh) > 0 { // [lydite:exclude_from_mutation][with no fresh rows fitBatch returns 0, so neither the deferred nor the write branch runs and the outcome is identical]
		id, err := newBatchID()
		if err != nil {
			return false, false, err
		}
		var n int
		var raw []byte
		var oversize []usage.Row
		for {
			n, raw, err = fitBatch(id, s.dest, keys, fresh, outboxLimit-ob.bytes)
			if err != nil {
				return false, false, err
			}
			if n == len(fresh) {
				break
			}
			alone, err := marshalBatch(id, s.dest, keys[n:n+1], fresh[n:n+1])
			if err != nil {
				return false, false, err
			}
			if int64(len(alone)) <= outboxLimit {
				break
			}
			oversize = append(oversize, fresh[n])
			record = append(record, keys[n].MessageID)
			keys = append(keys[:n:n], keys[n+1:]...)
			fresh = append(fresh[:n:n], fresh[n+1:]...)
		}
		if len(oversize) > 0 {
			if err := logOversize(s.dir, oversize); err != nil {
				return false, false, err
			}
			res.Rejected += len(oversize)
		}
		if n < len(fresh) {
			full = true
			res.Deferred += len(fresh) - n
		}
		if n > 0 {
			number := ob.highest + 1
			if err := writeBatch(s.dir, number, raw); err != nil {
				return false, false, err
			}
			ob.highest = number
			ob.bytes += int64(len(raw))
			for _, k := range keys[:n] {
				ob.pending[k] = struct{}{}
			}
			res.Batch = number
			res.Staged += n
			if s.hooks.AfterBatchWrite != nil {
				if err := s.hooks.AfterBatchWrite(); err != nil {
					return false, false, fmt.Errorf("usagestate: after batch write: %w", err)
				}
			}
			for _, k := range keys[:n] {
				record = append(record, k.MessageID)
			}
		}
	}

	for _, id := range record {
		led.add(fileKey, id)
	}
	return len(record) > 0, full, nil
}

// ReasonOversize is the rejected.log reason of a row too large for a batch of
// its own to fit the Outbox's bound.
const ReasonOversize = "row exceeds the outbox limit"

// logOversize appends one rejected.log line per row, under no batch, giving
// ReasonOversize. It runs before the Ledger records the rows, so a crash
// between the two logs them again on the next Stage rather than never.
func logOversize(dir string, rows []usage.Row) error {
	at := time.Now().UTC().Format(time.RFC3339)
	entries := make([][]byte, 0, len(rows))
	for _, r := range rows {
		raw, err := json.Marshal(rejectedEntry{At: at, SessionID: clipID(r.SessionID), MessageID: clipID(r.MessageID), Reason: ReasonOversize})
		if err != nil {
			return fmt.Errorf("usagestate: marshal rejected row: %w", err)
		}
		entries = append(entries, append(raw, '\n'))
	}
	return appendLog(dir, rejectedLogName, entries)
}

// fitBatch returns how many leading rows a new batch can hold within room
// bytes, and that batch serialised. When even one row does not fit it returns
// 0 and no bytes.
func fitBatch(id, dest string, keys []Key, rows []usage.Row, room int64) (int, []byte, error) {
	raw, err := marshalBatch(id, dest, keys, rows)
	if err != nil {
		return 0, nil, err // [lydite:exclude_from_mutation][the count is read only when the error is nil, and the caller returns on error before using it]
	}
	if int64(len(raw)) <= room {
		return len(rows), raw, nil
	}
	// The serialised size grows with the prefix length, so bisection finds
	// the longest prefix that fits. lo always fits; hi+1 never does.
	lo, hi := 0, len(rows)-1 // [lydite:exclude_from_mutation][the full set of rows is already known not to fit, so any upper bound at or above len(rows)-1 bisects to the same longest prefix]
	for lo < hi {
		mid := (lo + hi + 1) / 2
		b, err := marshalBatch(id, dest, keys[:mid], rows[:mid])
		if err != nil {
			return 0, nil, err
		}
		if int64(len(b)) <= room {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		return 0, nil, nil
	}
	raw, err = marshalBatch(id, dest, keys[:lo], rows[:lo])
	if err != nil {
		return 0, nil, err
	}
	return lo, raw, nil
}

// Pending returns every batch in the Outbox, oldest first, whatever
// destination each is bound to: choosing which to send is the caller's. A
// corrupt batch is
// moved aside to a quarantine name and left out; Stats lists it.
func (s *Store) Pending() (batches []Batch, err error) {
	lk, err := acquire(s.dir)
	if err != nil {
		return nil, err
	}
	defer func() {
		if rerr := lk.release(); rerr != nil && err == nil { // [lydite:exclude_from_mutation][the operator matters only when closing the lock descriptor fails, which needs fault injection to provoke]
			err = fmt.Errorf("usagestate: release lock: %w", rerr)
		}
	}()
	ob, _, err := readOutbox(s.dir, true, true)
	if err != nil {
		return nil, err
	}
	return ob.batches, nil
}

// Bind binds b to dest, rewriting its file with the same id, keys and rows,
// and returns the batch as rewritten. It reports false, writing nothing, when
// b's number no longer holds b: it was acknowledged, or a later batch reuses
// the number. A batch already bound to dest is returned as it is.
func (s *Store) Bind(b Batch, dest string) (out Batch, ok bool, err error) {
	lk, err := acquire(s.dir)
	if err != nil {
		return b, false, err
	}
	defer func() {
		if rerr := lk.release(); rerr != nil && err == nil { // [lydite:exclude_from_mutation][the operator matters only when closing the lock descriptor fails, which needs fault injection to provoke]
			err = fmt.Errorf("usagestate: release lock: %w", rerr)
		}
	}()
	path := filepath.Join(outboxDir(s.dir), batchFileName(b.Number))
	raw, err := os.ReadFile(path) // #nosec G304 -- agtk's own batch file in its state directory
	if errors.Is(err, fs.ErrNotExist) {
		return b, false, nil
	}
	if err != nil {
		return b, false, fmt.Errorf("usagestate: read %s: %w", path, err)
	}
	var head batchHeadDoc
	if json.Unmarshal(raw, &head) != nil {
		return b, false, nil
	}
	on, perr := parseBatch(b.Number, raw, false)
	if perr != nil || on.ID != b.ID {
		return b, false, nil
	}
	b.Destination = dest
	if head.Destination == dest {
		return b, true, nil
	}
	head.Destination = dest
	rewritten, err := json.Marshal(head)
	if err != nil {
		return b, false, fmt.Errorf("usagestate: marshal batch: %w", err)
	}
	rewritten = append(rewritten, '\n')
	if err := writeBatch(s.dir, b.Number, rewritten); err != nil {
		return b, false, err
	}
	b.Bytes = int64(len(rewritten))
	return b, true, nil
}

// Ack removes b from the Outbox once Ingest has accepted it. Acknowledging a
// batch that is already gone is not an error, and a later batch that reuses
// b's number is never removed in b's place. A batch with rejected rows is
// acknowledged through AckRejected, which also logs them.
func (s *Store) Ack(b Batch) error {
	return s.AckRejected(b, nil)
}

// Stats describes the state directory.
type Stats struct {
	// LedgerFiles is how many transcripts the Ledger has an entry for.
	LedgerFiles int
	// SentIDs is how many message ids the Ledger records across them.
	SentIDs int
	// PendingBatches, PendingRows and PendingBytes describe the Outbox.
	PendingBatches int
	PendingRows    int
	PendingBytes   int64
	// Quarantined names every corrupt file moved aside in the directory, by
	// this call or an earlier one.
	Quarantined []string
}

// Stats reports the size of the Ledger and the Outbox. Like Pending, it moves
// a corrupt Ledger or batch aside, and lists every quarantined file present.
func (s *Store) Stats() (st Stats, err error) {
	lk, err := acquire(s.dir)
	if err != nil {
		return st, err
	}
	defer func() {
		if rerr := lk.release(); rerr != nil && err == nil { // [lydite:exclude_from_mutation][the operator matters only when closing the lock descriptor fails, which needs fault injection to provoke]
			err = fmt.Errorf("usagestate: release lock: %w", rerr)
		}
	}()
	led, _, err := loadLedger(s.dir)
	if err != nil {
		return st, err
	}
	ob, _, err := readOutbox(s.dir, true, false)
	if err != nil {
		return st, err
	}
	st.LedgerFiles = len(led.files)
	st.SentIDs = led.sentCount()
	st.PendingBatches = len(ob.batches)
	for _, b := range ob.batches {
		st.PendingRows += b.rowCount
	}
	st.PendingBytes = ob.bytes
	st.Quarantined, err = quarantinedFiles(s.dir)
	if err != nil {
		return st, err
	}
	return st, nil
}

// Unsent returns the rows of fileKey that a Stage would stage now: those whose
// message id is neither in the Ledger nor pending in the Outbox, first
// occurrence of each id only, in input order. It writes nothing: a corrupt
// Ledger reads as empty and a corrupt batch is skipped, both left in place for
// the next Stage to move aside. It is a preview; Stage filters again under
// its own lock.
func (s *Store) Unsent(fileKey string, rows []usage.Row) (out []usage.Row, err error) {
	lk, err := acquire(s.dir)
	if err != nil {
		return nil, err
	}
	defer func() {
		if rerr := lk.release(); rerr != nil && err == nil { // [lydite:exclude_from_mutation][the operator matters only when closing the lock descriptor fails, which needs fault injection to provoke]
			err = fmt.Errorf("usagestate: release lock: %w", rerr)
		}
	}()
	led := peekLedger(s.dir)
	ob, _, err := readOutbox(s.dir, false, false)
	if err != nil {
		return nil, err
	}
	seen := map[string]struct{}{}
	for _, r := range rows {
		if _, dup := seen[r.MessageID]; dup {
			continue
		}
		seen[r.MessageID] = struct{}{}
		if led.has(fileKey, r.MessageID) {
			continue
		}
		if _, ok := ob.pending[Key{FileKey: fileKey, MessageID: r.MessageID}]; ok {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// peekLedger reads dir's Ledger without moving a corrupt one aside: a missing,
// unreadable or unparsable Ledger reads as empty.
func peekLedger(dir string) *ledger {
	raw, err := os.ReadFile(filepath.Join(dir, ledgerFileName)) // #nosec G304 -- agtk's own Ledger in its state directory
	if err != nil {
		return newLedger()
	}
	l, err := parseLedger(raw)
	if err != nil {
		return newLedger()
	}
	return l
}
