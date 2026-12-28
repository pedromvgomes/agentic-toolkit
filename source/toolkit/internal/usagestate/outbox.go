package usagestate

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
)

const (
	outboxDirName = "outbox"

	// batchSuffix ends every batch file name; the rest of the name is the
	// batch number. Temporary and quarantined files do not end in it, so a
	// directory scan never mistakes them for batches.
	batchSuffix = ".json"

	// batchVersion is the `version` a batch document carries. A document with
	// any other version is corrupt, not guessed at.
	batchVersion = 2
)

// Batch is one file of the Outbox.
type Batch struct {
	// Number orders batches: a new batch is numbered one past the highest in
	// the Outbox when it is written.
	Number int
	// ID tells this batch apart from a later one written under the same
	// Number after this one was acknowledged or dropped. Ack removes only the
	// batch whose ID it is given.
	ID string
	// Destination is the ingest destination the batch was staged for, as
	// usagetoken.Token.Destination gives it, or "" for an unbound batch
	// staged by a Store given none. It names no secret.
	Destination string
	Rows        []usagerow.Row
	// Bytes is the batch file's serialised size.
	Bytes int64

	// requestIDs are the request ids of the file's rows, in order, set
	// whether or not Rows was decoded.
	requestIDs []string
}

// batchDoc is the on-disk form:
//
//	{"version": 2, "id": "<hex>", "destination": "<destination>", "rows": [{"request_id": ..., ...}]}
//
// destination is left out of an unbound batch, so a document without it
// reads as unbound.
type batchDoc struct {
	Version     int            `json:"version"`
	ID          string         `json:"id"`
	Destination string         `json:"destination,omitempty"`
	Rows        []usagerow.Row `json:"rows"`
}

func outboxDir(dir string) string {
	return filepath.Join(dir, outboxDirName)
}

func batchFileName(number int) string {
	return fmt.Sprintf("%08d%s", number, batchSuffix)
}

// batchNumber parses a batch file name, reporting false for any name that is
// not one.
func batchNumber(name string) (int, bool) {
	digits, ok := strings.CutSuffix(name, batchSuffix)
	if !ok || digits == "" {
		return 0, false // [lydite:exclude_from_mutation][every caller reads the number only when the bool is true, so the value returned beside false is never observed]
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0, false // [lydite:exclude_from_mutation][every caller reads the number only when the bool is true, so the value returned beside false is never observed]
		}
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 0, false // [lydite:exclude_from_mutation][every caller reads the number only when the bool is true, so the value returned beside false is never observed]
	}
	return n, true
}

func newBatchID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("usagestate: batch id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

func marshalBatch(id, dest string, rows []usagerow.Row) ([]byte, error) {
	raw, err := json.Marshal(batchDoc{Version: batchVersion, ID: id, Destination: dest, Rows: rows})
	if err != nil {
		return nil, fmt.Errorf("usagestate: marshal batch: %w", err)
	}
	return append(raw, '\n'), nil
}

// batchHeadDoc is batchDoc with the rows left undecoded, so Bind rewrites a
// batch's destination without re-encoding its rows.
type batchHeadDoc struct {
	Version     int               `json:"version"`
	ID          string            `json:"id"`
	Destination string            `json:"destination,omitempty"`
	Rows        []json.RawMessage `json:"rows"`
}

// batchKeysDoc is batchDoc with only each row's request id decoded, for
// callers that need a batch's keys and not its rows.
type batchKeysDoc struct {
	Version     int    `json:"version"`
	ID          string `json:"id"`
	Destination string `json:"destination,omitempty"`
	Rows        []struct {
		RequestID string `json:"request_id"`
	} `json:"rows"`
}

// parseBatch decodes a batch file. The rows are decoded into Batch.Rows only
// when withRows is true; the document is validated the same way either way.
func parseBatch(number int, raw []byte, withRows bool) (Batch, error) {
	var doc batchKeysDoc
	var rows []usagerow.Row
	var ids []string
	if withRows {
		var full batchDoc
		if err := json.Unmarshal(raw, &full); err != nil {
			return Batch{}, err
		}
		doc = batchKeysDoc{Version: full.Version, ID: full.ID, Destination: full.Destination}
		rows = full.Rows
		for _, r := range rows {
			ids = append(ids, r.RequestID)
		}
	} else {
		if err := json.Unmarshal(raw, &doc); err != nil {
			return Batch{}, err
		}
		for _, r := range doc.Rows {
			ids = append(ids, r.RequestID)
		}
	}
	if doc.Version != batchVersion {
		return Batch{}, fmt.Errorf("version %d, want %d", doc.Version, batchVersion)
	}
	if doc.ID == "" {
		return Batch{}, errors.New("no batch id")
	}
	return Batch{Number: number, ID: doc.ID, Destination: doc.Destination, Rows: rows, Bytes: int64(len(raw)), requestIDs: ids}, nil
}

// outbox is the Outbox as one scan of its directory found it.
type outbox struct {
	batches []Batch // ordered by Number
	// pending counts the batches holding each request id. A Stage that ends
	// between writing its batch and deleting the ones it displaces can leave
	// an id in two.
	pending map[string]int
	bytes   int64
	highest int // highest batch number seen, 0 when there is none
}

// batchCache holds what the last scan of the Outbox read from each batch file,
// by file name, so a scan reads only the files that are new or changed and
// those whose rows it needs. The directory stays the source of truth: an entry is used only
// while the file still matches the one it was read from.
type batchCache struct {
	mu sync.Mutex
	// files is replaced whole by each scan and never modified once stored.
	files map[string]cachedBatch
	// onRead is a test seam called with the name of each batch file a scan
	// reads; nil in production.
	onRead func(name string)
}

// cachedBatch is a parsed batch without its rows, and the file it came from as
// it was before the read.
type cachedBatch struct {
	info  fs.FileInfo
	batch Batch
}

// matches reports whether fi is the file c was read from, unchanged. The mode
// is compared so that a file made unreadable is read again, and found corrupt.
func (c cachedBatch) matches(fi fs.FileInfo) bool {
	return c.info != nil && os.SameFile(c.info, fi) && c.info.Size() == fi.Size() &&
		c.info.ModTime().Equal(fi.ModTime()) && c.info.Mode() == fi.Mode()
}

func (c *batchCache) load() map[string]cachedBatch {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.files
}

func (c *batchCache) store(files map[string]cachedBatch) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.files = files
}

// readOutbox is batchCache.readOutbox with nothing cached: it reads every
// batch file.
func readOutbox(dir string, mend, withRows bool) (ob *outbox, corrupt []string, err error) {
	return new(batchCache).readOutbox(dir, mend, withRows)
}

// readOutbox scans dir's Outbox. A missing directory is an empty Outbox. When
// mend is true, a batch file that cannot be read or parsed is moved aside and
// its quarantine name returned in corrupt; when it is false the file is left in
// place and skipped, its own path returned in corrupt, so the scan writes
// nothing. Either way a corrupt batch never stops the scan. A skipped or
// quarantined batch still counts towards highest, so a new batch is never
// written over it. Batch.Rows is filled only when withRows is true; the request
// ids come either way. Given dests, only a batch bound to one of them is sure to
// have its rows. A file unchanged since the last scan is taken from the cache
// unless its rows are wanted.
// An Outbox directory that is a symlink, is owned by another account or is
// writable by one is an error, as it is to writeBatch: a batch planted there
// would be sent under the operator's credential.
func (c *batchCache) readOutbox(dir string, mend, withRows bool, dests ...string) (ob *outbox, corrupt []string, err error) {
	ob = &outbox{pending: map[string]int{}}
	odir := outboxDir(dir)
	fi, err := os.Lstat(odir)
	if errors.Is(err, fs.ErrNotExist) {
		return ob, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("usagestate: stat %s: %w", odir, err)
	}
	if err := checkDir(odir, fi); err != nil {
		return nil, nil, err
	}
	entries, err := os.ReadDir(odir)
	if errors.Is(err, fs.ErrNotExist) {
		return ob, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("usagestate: read %s: %w", odir, err)
	}
	cached := c.load()
	scanned := make(map[string]cachedBatch, len(cached))
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		n, ok := batchNumber(e.Name())
		if !ok {
			continue
		}
		if n > ob.highest { // [lydite:exclude_from_mutation][at n == ob.highest the assignment stores the value highest already holds, so > and >= behave identically]
			ob.highest = n
		}
		path := filepath.Join(odir, e.Name())
		// The file is described before it is read, so one replaced between the
		// two is cached under a description it does not match.
		info, rerr := e.Info()
		prev := cached[e.Name()]
		b := prev.batch
		wanted := withRows && (len(dests) == 0 || slices.Contains(dests, b.Destination))
		if rerr == nil && (wanted || !prev.matches(info)) {
			if c.onRead != nil {
				c.onRead(e.Name())
			}
			var raw []byte
			raw, rerr = os.ReadFile(path) // #nosec G304 -- agtk's own batch file in its state directory
			if rerr == nil {
				b, rerr = parseBatch(n, raw, withRows)
			}
		}
		if errors.Is(rerr, fs.ErrNotExist) {
			continue
		}
		if rerr != nil {
			if !mend {
				corrupt = append(corrupt, path)
				continue
			}
			q, qerr := quarantine(path)
			if qerr != nil {
				return nil, nil, qerr
			}
			corrupt = append(corrupt, q)
			continue
		}
		ob.batches = append(ob.batches, b)
		head := b
		head.Rows = nil
		scanned[e.Name()] = cachedBatch{info: info, batch: head}
		ob.bytes += b.Bytes
		for _, id := range b.requestIDs {
			ob.pending[id]++
		}
	}
	c.store(scanned)
	sort.Slice(ob.batches, func(i, j int) bool { return ob.batches[i].Number < ob.batches[j].Number }) // [lydite:exclude_from_mutation][the comparator differs between < and <= only for two batches with the same number, whose relative order sort.Slice leaves unspecified either way]
	return ob, corrupt, nil
}

// writeBatch writes raw, a serialised batch, into dir's Outbox as batch
// number, creating the Outbox when absent.
func writeBatch(dir string, number int, raw []byte) error {
	odir := outboxDir(dir)
	if err := EnsureDir(odir); err != nil {
		return err
	}
	return WriteFileAtomic(filepath.Join(odir, batchFileName(number)), raw)
}

// removeBatch deletes b's file from dir's Outbox when the file there is still
// b. A file already gone, because it was acknowledged or dropped, or one
// holding a later batch under the same number, is left alone and is not an
// error. A file that no longer parses is left for
// the next scan to quarantine.
func removeBatch(dir string, b Batch) error {
	path := filepath.Join(outboxDir(dir), batchFileName(b.Number))
	raw, err := os.ReadFile(path) // #nosec G304 -- agtk's own batch file in its state directory
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("usagestate: read %s: %w", path, err)
	}
	on, perr := parseBatch(b.Number, raw, false)
	if perr != nil || on.ID != b.ID {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("usagestate: remove %s: %w", path, err)
	}
	return nil
}

// quarantinedFiles lists every quarantined file in dir and its Outbox.
func quarantinedFiles(dir string) ([]string, error) {
	var out []string
	for _, d := range []string{dir, outboxDir(dir)} {
		entries, err := os.ReadDir(d)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("usagestate: read %s: %w", d, err)
		}
		for _, e := range entries {
			if strings.Contains(e.Name(), ".corrupt-") {
				out = append(out, filepath.Join(d, e.Name()))
			}
		}
	}
	sort.Strings(out)
	return out, nil
}
