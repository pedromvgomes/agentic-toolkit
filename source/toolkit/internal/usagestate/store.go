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

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
)

// Hooks is a test seam: it lets a test interrupt a Store between the steps of
// an operation. Production callers use Open, which sets none.
type Hooks struct {
	// AfterBatchWrite runs in Stage once the new batch file is written and
	// before the batches it displaces are deleted. A non-nil error makes Stage
	// return it there, leaving the Outbox over its bound, as a crash between
	// the two would.
	AfterBatchWrite func() error
	// AfterRejectLog runs in AckRejected once the rejected rows are logged and
	// before the batch is removed. A non-nil error makes AckRejected return it
	// there, leaving the batch pending with its rejects already logged.
	AfterRejectLog func() error
}

// Store is the Outbox in one state directory. Every method but FlushState
// takes the directory's lock for its whole duration, so concurrent callers in
// this process or any other see each operation whole.
type Store struct {
	dir   string
	hooks Hooks
	// maxBytes bounds the serialised size of every batch in the Outbox
	// together; 0 holds nothing.
	maxBytes int64
	// dest is the destination every batch this Store stages is bound to; ""
	// stages unbound batches.
	dest string
	// cache is shared by every copy WithDestination makes.
	cache *batchCache
	// turn is held by the caller that has, or is trying for, the state lock;
	// every copy WithDestination makes shares it. See acquire.
	turn chan struct{}
}

// Open returns the Store in dir, creating dir when absent, holding at most
// maxBytes of serialised batches. dir is usually what Dir returns and
// maxBytes is usage.outbox_max_bytes. A maxBytes of 0 holds nothing; a
// negative one is an error.
func Open(dir string, maxBytes int64) (*Store, error) {
	return OpenWith(dir, maxBytes, Hooks{})
}

// OpenWith is Open with hooks set. See Hooks.
func OpenWith(dir string, maxBytes int64, h Hooks) (*Store, error) {
	if maxBytes < 0 {
		return nil, fmt.Errorf("usagestate: outbox bound %d is negative", maxBytes)
	}
	if err := EnsureDir(dir); err != nil {
		return nil, err
	}
	return &Store{dir: dir, hooks: h, maxBytes: maxBytes, cache: &batchCache{}, turn: make(chan struct{}, 1)}, nil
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
	// Skipped is how many rows were already pending in a batch that survives
	// the call, or repeated a request id earlier in the input.
	Skipped int
	// NotHeld is how many rows the Outbox did not take because its bound is
	// 0: every row given. The caller forwards them itself.
	NotHeld int
	// Dropped is how many rows were let go to keep the Outbox within its
	// bound: those of the older batches deleted to make room that the new
	// batch does not hold, and the oldest of the given rows when they do not
	// fit the bound together.
	Dropped int
	// Rejected is how many rows were too large for a batch of their own to
	// fit the bound. Each is logged to rejected.log.
	Rejected int
	// Quarantined names the corrupt files this call moved aside.
	Quarantined []string
}

// Stage writes every row whose request id is not already pending in the
// Outbox to one new batch, first occurrence of each id only. A row counts as
// pending only when the batch holding its id survives the call: a row whose
// batch is deleted to make room is staged in the new batch like a new one.
// When nothing is new, no batch is written. There is no record of rows already delivered: a
// row the Outbox no longer holds is staged again if it is given again.
//
// The Outbox holds at most the Store's bound of serialised batches. A row
// whose batch alone would exceed the bound is logged to rejected.log and left
// out. When the new batch does not fit beside the batches already pending,
// whole batches are deleted oldest first until it does, also when the bound
// was lowered below what they hold; when it does not fit the bound even alone,
// its oldest rows are left out until it does. Either way the rows let go are
// counted in StageResult.Dropped and not recorded anywhere. The new batch is
// written before any batch is deleted, so a crash between the two leaves
// every file whole and the Outbox over its bound until the next Stage. It can
// also leave a row given again in two batches, the new one and a displaced
// one, until the older is displaced or acknowledged; Pending returns both
// copies meanwhile, and Stage and Stats count the row once.
//
// A bound of 0 holds nothing: Stage reads and writes nothing and reports
// every row as NotHeld.
func (s *Store) Stage(rows []usagerow.Row) (res StageResult, err error) {
	if s.maxBytes == 0 {
		res.NotHeld = len(rows)
		return res, nil
	}
	lk, err := s.acquire()
	if err != nil {
		return res, err
	}
	defer func() {
		if rerr := lk.release(); rerr != nil && err == nil { // [lydite:exclude_from_mutation][the operator matters only when closing the lock descriptor fails, which needs fault injection to provoke]
			err = fmt.Errorf("usagestate: release lock: %w", rerr)
		}
	}()

	ob, qs, err := s.cache.readOutbox(s.dir, true, false)
	res.Quarantined = append(res.Quarantined, qs...)
	if err != nil {
		return res, err
	}

	var given []usagerow.Row
	seen := map[string]struct{}{}
	for _, r := range rows {
		if _, dup := seen[r.RequestID]; dup {
			res.Skipped++
			continue
		}
		seen[r.RequestID] = struct{}{}
		given = append(given, r)
	}

	// A given row is already pending only while a batch holding its id
	// survives this call: ob.pending counts the surviving batches holding each
	// id. Displacing the last of them re-admits a given row, which can grow
	// the new batch and displace more. Displaced batches are a prefix of
	// ob.batches that only grows, so the loop ends.
	var (
		id         string
		candidates []usagerow.Row
		fresh      []usagerow.Row
		oversize   []usagerow.Row
		raw        []byte
		fitDropped int
		displaced  int
	)
	for {
		candidates = nil
		for _, r := range given {
			if ob.pending[r.RequestID] == 0 {
				candidates = append(candidates, r)
			}
		}
		if len(candidates) == 0 {
			break
		}
		if id == "" {
			if id, err = newBatchID(); err != nil {
				return res, err
			}
		}
		fresh, oversize, raw, fitDropped, err = fitBatch(id, s.dest, candidates, s.maxBytes)
		if err != nil {
			return res, err
		}
		if len(fresh) == 0 {
			break
		}
		held := ob.bytes
		for _, b := range ob.batches[:displaced] {
			held -= b.Bytes
		}
		// The candidates change, and the batch has to be fitted again, only
		// when a displaced batch held the last surviving copy of a given id.
		readmitted := false
		for _, b := range ob.batches[displaced:] {
			if held+int64(len(raw)) <= s.maxBytes {
				break
			}
			held -= b.Bytes
			displaced++
			for _, rid := range b.requestIDs {
				ob.pending[rid]--
				if _, given := seen[rid]; given && ob.pending[rid] == 0 {
					readmitted = true
				}
			}
		}
		if !readmitted {
			break
		}
	}
	res.Skipped += len(given) - len(candidates)
	if len(oversize) > 0 {
		if err := logOversize(s.dir, oversize); err != nil {
			return res, err
		}
		res.Rejected += len(oversize)
	}
	if len(fresh) == 0 {
		return res, nil
	}

	// A displaced row given in this call is counted where it ended: staged,
	// rejected or, in fitDropped, left out of the new batch. Any other id of a
	// displaced batch is dropped once, unless a surviving batch still holds it.
	considered := make(map[string]struct{}, len(candidates))
	for _, r := range candidates {
		considered[r.RequestID] = struct{}{}
	}
	res.Dropped += fitDropped
	for _, b := range ob.batches[:displaced] {
		for _, rid := range b.requestIDs {
			if _, ok := considered[rid]; ok || ob.pending[rid] > 0 {
				continue
			}
			considered[rid] = struct{}{}
			res.Dropped++
		}
	}

	number := ob.highest + 1
	if err := writeBatch(s.dir, number, raw); err != nil {
		return res, err
	}
	res.Batch = number
	res.Staged = len(fresh)
	if s.hooks.AfterBatchWrite != nil {
		if err := s.hooks.AfterBatchWrite(); err != nil {
			return res, fmt.Errorf("usagestate: after batch write: %w", err)
		}
	}
	for _, b := range ob.batches[:displaced] {
		if err := removeBatch(s.dir, b); err != nil {
			return res, err
		}
	}
	return res, nil
}

// ReasonOversize is the rejected.log reason of a row too large for a batch of
// its own to fit the Outbox's bound.
const ReasonOversize = "row exceeds the outbox limit"

// logOversize appends one rejected.log line per row, under no batch, giving
// ReasonOversize.
func logOversize(dir string, rows []usagerow.Row) error {
	at := time.Now().UTC().Format(time.RFC3339)
	entries := make([][]byte, 0, len(rows))
	for _, r := range rows {
		raw, err := json.Marshal(rejectedEntry{At: at, RequestID: clipID(r.RequestID), Reason: ReasonOversize})
		if err != nil {
			return fmt.Errorf("usagestate: marshal rejected row: %w", err)
		}
		entries = append(entries, append(raw, '\n'))
	}
	return appendLog(dir, rejectedLogName, entries)
}

// fitBatch returns the rows of a batch built from rows within room bytes,
// the rows too large for a batch of their own to fit, the batch serialised,
// and how many of the other rows were left out, oldest first, to fit it.
func fitBatch(id, dest string, rows []usagerow.Row, room int64) (kept, oversize []usagerow.Row, raw []byte, left int, err error) {
	raw, err = marshalBatch(id, dest, rows)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	if int64(len(raw)) <= room {
		return rows, nil, raw, 0, nil
	}
	// Every row fits a batch of its own whenever the whole batch fits, so
	// rows are measured alone only when it does not.
	for _, r := range rows {
		alone, err := marshalBatch(id, dest, []usagerow.Row{r})
		if err != nil {
			return nil, nil, nil, 0, err
		}
		if int64(len(alone)) > room {
			oversize = append(oversize, r)
			continue
		}
		kept = append(kept, r)
	}
	if len(kept) == 0 {
		return nil, oversize, nil, 0, nil
	}
	n, raw, err := fitNewest(id, dest, kept, room)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	return kept[len(kept)-n:], oversize, raw, len(kept) - n, nil
}

// fitNewest returns how many trailing rows a batch can hold within room
// bytes, and that batch serialised. Every row must fit a batch of its own, so
// it returns at least one.
func fitNewest(id, dest string, rows []usagerow.Row, room int64) (int, []byte, error) {
	// The serialised size grows with the suffix length, so bisection finds
	// the longest suffix that fits. lo always fits; hi+1 never does.
	lo, hi := 1, len(rows)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		b, err := marshalBatch(id, dest, rows[len(rows)-mid:])
		if err != nil {
			return 0, nil, err
		}
		if int64(len(b)) <= room {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	raw, err := marshalBatch(id, dest, rows[len(rows)-lo:])
	if err != nil {
		return 0, nil, err
	}
	return lo, raw, nil
}

// Pending returns every batch in the Outbox, oldest first, whatever
// destination each is bound to. A corrupt batch is moved aside to a quarantine
// name and left out; Stats lists it.
func (s *Store) Pending() ([]Batch, error) {
	return s.pending()
}

// PendingHere is Pending for the batches bound to the Store's destination
// only. A batch bound to another is read once and not again until its file
// changes.
func (s *Store) PendingHere() ([]Batch, error) {
	batches, err := s.pending(s.dest)
	return slices.DeleteFunc(batches, func(b Batch) bool { return b.Destination != s.dest }), err
}

// pending returns every batch in the Outbox, oldest first, with the rows of
// those bound to one of dests, or of all when none is given.
func (s *Store) pending(dests ...string) (batches []Batch, err error) {
	lk, err := s.acquire()
	if err != nil {
		return nil, err
	}
	defer func() {
		if rerr := lk.release(); rerr != nil && err == nil { // [lydite:exclude_from_mutation][the operator matters only when closing the lock descriptor fails, which needs fault injection to provoke]
			err = fmt.Errorf("usagestate: release lock: %w", rerr)
		}
	}()
	ob, _, err := s.cache.readOutbox(s.dir, true, true, dests...)
	if err != nil {
		return nil, err
	}
	return ob.batches, nil
}

// Bind binds b to dest, rewriting its file with the same id and rows, and
// returns the batch as rewritten. It reports false, writing nothing, when b's
// number no longer holds b: it was acknowledged or dropped, or a later batch
// reuses the number. A batch already bound to dest is returned as it is.
func (s *Store) Bind(b Batch, dest string) (out Batch, ok bool, err error) {
	lk, err := s.acquire()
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
// batch that is already gone, acknowledged or dropped by a Stage after b was
// read, is not an error, and a later batch that reuses
// b's number is never removed in b's place. A batch with rejected rows is
// acknowledged through AckRejected, which also logs them.
func (s *Store) Ack(b Batch) error {
	_, err := s.AckRejected(b, nil)
	return err
}

// Stats describes the state directory.
type Stats struct {
	// PendingBatches, PendingRows and PendingBytes describe the Outbox.
	// PendingRows counts each request id once, however many batches hold it.
	PendingBatches int
	PendingRows    int
	PendingBytes   int64
	// Quarantined names every corrupt file moved aside in the directory, by
	// this call or an earlier one.
	Quarantined []string
	// Counters are the Collector's counters.
	Counters Counters
}

// Stats reports the size of the Outbox. Like Pending, it moves a corrupt
// batch aside, and lists every quarantined file present.
func (s *Store) Stats() (st Stats, err error) {
	lk, err := s.acquire()
	if err != nil {
		return st, err
	}
	defer func() {
		if rerr := lk.release(); rerr != nil && err == nil { // [lydite:exclude_from_mutation][the operator matters only when closing the lock descriptor fails, which needs fault injection to provoke]
			err = fmt.Errorf("usagestate: release lock: %w", rerr)
		}
	}()
	ob, _, err := s.cache.readOutbox(s.dir, true, false)
	if err != nil {
		return st, err
	}
	st.PendingBatches = len(ob.batches)
	st.PendingRows = len(ob.pending)
	st.PendingBytes = ob.bytes
	if st.Counters, err = readCounters(s.dir); err != nil {
		return st, err
	}
	st.Quarantined, err = quarantinedFiles(s.dir)
	if err != nil {
		return st, err
	}
	return st, nil
}
