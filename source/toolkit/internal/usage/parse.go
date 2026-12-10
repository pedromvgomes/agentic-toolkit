package usage

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

// syntheticModel is the model Claude Code records on assistant messages it
// writes itself, which no model produced and no token was spent on.
const syntheticModel = "<synthetic>"

// Options carries the values a row takes from the reader rather than from
// the transcript.
type Options struct {
	// AgtkVersion is stamped on every row as Row.AgtkVersion.
	AgtkVersion string
}

// Result is what one transcript yields.
type Result struct {
	// Rows holds one row per complete assistant message, in the order each
	// message id first appears in the file.
	Rows []Row
	// Held lists the message that is not yet complete: the file's last
	// assistant message when none of its records carries a stop_reason.
	// It is the only message a transcript still being written can leave
	// open, and it becomes a row once the transcript moves past it.
	Held []MessageRef
	// Skipped counts lines that fail to decode and assistant records that
	// carry no message id, no usage, or the synthetic model. Blank lines and
	// records of any other type are not counted.
	Skipped int
	// From is the byte offset the parse started at: the Resume it was given
	// when that still described the file, 0 otherwise.
	From int64
	// Next is where a later parse of the file, grown only by appending, may
	// start: the start of the line holding the first record of a held
	// message, or else the end of the last newline-terminated line read.
	// Every message with a usable record before Next.Offset is complete, and
	// its row is in Rows of this parse or of an earlier parse of the file
	// this one resumed from, directly or through others.
	Next Resume
}

// Resume is a point a parse of a transcript may start at, and a digest of the
// bytes before it that tells the file it was taken from apart from one that
// was truncated since or differs at either end of those bytes. The zero
// Resume starts at byte zero.
type Resume struct {
	Offset int64
	// Digest is the hex SHA-256 of Offset and the first and last
	// resumeWindow bytes before it.
	Digest string
	// StoppedIDs lists, in order of first appearance, the message ids whose
	// records before Offset carry a stop_reason and no usable usage. A parse
	// resumed at Offset counts each as stopped, as a parse from byte zero
	// does. It holds at most MaxStoppedIDs ids, the most recent ones; a
	// Resume holding more is not one a parse returns, and a parse given one
	// starts at byte zero.
	StoppedIDs []string
}

// MaxStoppedIDs bounds Resume.StoppedIDs. A parse that would carry more drops
// the oldest: the ids it was resumed with first, then the earliest it read,
// down to MaxStoppedIDs. Next never moves back for them, so every parse
// advances. A dropped id's later records read as an unstopped message's: its
// row comes once a record of another message follows, and until then it is
// held.
const MaxStoppedIDs = 256

// resumeWindow is how many bytes at each end of the parsed prefix Digest
// covers. The bytes just before a resume point are whole transcript lines,
// each carrying a timestamp and a uuid, so a file rewritten under the same
// name differs there.
const resumeWindow = 4096

// record is the subset of a transcript line a row is built from. Every other
// field is ignored.
type record struct {
	Type        string   `json:"type"`
	Version     string   `json:"version"`
	SessionID   string   `json:"sessionId"`
	Timestamp   string   `json:"timestamp"`
	IsSidechain bool     `json:"isSidechain"`
	Entrypoint  string   `json:"entrypoint"`
	Cwd         string   `json:"cwd"`
	GitBranch   string   `json:"gitBranch"`
	Message     *message `json:"message"`
}

type message struct {
	ID    string `json:"id"`
	Model string `json:"model"`
	// StopReason is raw so that an absent value and JSON null both read as
	// "not stopped", and any other value reads as stopped.
	StopReason json.RawMessage `json:"stop_reason"`
	Usage      *tokenUsage     `json:"usage"`
}

type tokenUsage struct {
	InputTokens          int64 `json:"input_tokens"`
	OutputTokens         int64 `json:"output_tokens"`
	CacheReadInputTokens int64 `json:"cache_read_input_tokens"`
	CacheCreation        *struct {
		Ephemeral5m int64 `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
	OutputTokensDetails *struct {
		ThinkingTokens int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

func (m *message) stopped() bool {
	raw := bytes.TrimSpace(m.StopReason)
	return len(raw) > 0 && !bytes.Equal(raw, []byte("null"))
}

// pending is one message id's state while the file is read.
type pending struct {
	winner  *record
	stopped bool
	// first is the offset of the line holding the id's first record.
	first int64
	// carried is set for an id the parse was resumed with in
	// Resume.StoppedIDs, whose records all lie before the parse's start.
	carried bool
}

// stoppedBefore returns the StoppedIDs of a parse whose Next is next: the ids,
// in seen order, that are stopped with no usable record and whose first record
// lies before next, carried ones first. When those exceed MaxStoppedIDs, only
// the last MaxStoppedIDs of them are kept, so the carried ones are dropped
// before any this parse read, and next never moves back to read them again.
func stoppedBefore(seen []string, byID map[string]*pending, next int64) []string {
	var stopped []string
	for _, id := range seen {
		p := byID[id]
		if p.stopped && p.winner == nil && (p.carried || p.first < next) {
			stopped = append(stopped, id)
		}
	}
	if len(stopped) > MaxStoppedIDs {
		stopped = stopped[len(stopped)-MaxStoppedIDs:]
	}
	return stopped
}

// ParseFile reads the Claude Code transcript at path and returns its Usage
// rows.
//
// A streamed message is written as several records sharing one message id,
// not necessarily adjacent. The last usable record in file order wins, and
// every field of the row comes from it. A message is complete when any of
// its records not of the synthetic model carries a stop_reason, or when a
// record of a different
// assistant message follows its last record; only the file's final
// assistant message can be neither, and it is held rather than emitted.
//
// A line that fails to decode is skipped, so a transcript still being
// written is read up to its last complete line. Only failing to open or
// read the file is an error.
func ParseFile(path string, opts Options) (Result, error) {
	return ParseFileContext(context.Background(), path, opts)
}

// ParseFileContext is ParseFile ending early when ctx does. ctx is checked
// before each line is read, so a large transcript is abandoned within one
// line of ctx ending; the rows read by then are discarded and ctx's error is
// returned, because a partial file would stage rows its later lines replace.
func ParseFileContext(ctx context.Context, path string, opts Options) (Result, error) {
	return ParseFileFrom(ctx, path, opts, Resume{})
}

// ParseFileFrom is ParseFileContext starting at from.Offset when the file is
// still the one from was taken from: at least from.Offset bytes long, with
// from.Digest over its bytes before that offset, and from holding at most
// MaxStoppedIDs stopped ids. Otherwise, as when the file was truncated or
// replaced, it parses from byte zero. Result.From says which.
//
// Started at a Next an earlier parse returned, it yields every row a parse
// from byte zero yields for a message whose first record lies after the
// offset. A message with records on both sides is complete before the offset
// by Next's definition; it can come back as a row again, built from its later
// records only, which a caller that keys rows by message id already holds.
// A message whose records before the offset carry a stop_reason but no usable
// usage is in from.StoppedIDs unless MaxStoppedIDs dropped it, and its records
// after the offset yield the row or the held message a parse from byte zero
// yields; a dropped one's are read as described at MaxStoppedIDs.
func ParseFileFrom(ctx context.Context, path string, opts Options, from Resume) (Result, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return Result{}, err
	}
	defer f.Close()

	var res Result
	if from.Offset > 0 && len(from.StoppedIDs) <= MaxStoppedIDs {
		if ok, err := resumable(f, from); err != nil {
			return Result{}, err
		} else if ok {
			if _, err := f.Seek(from.Offset, io.SeekStart); err != nil {
				return Result{}, err
			}
			res.From = from.Offset
		}
	}

	// order lists ids by their first usable record; seen lists every id by
	// its first appearance, the carried ones first.
	var order, seen []string
	byID := map[string]*pending{}
	if res.From > 0 {
		for _, id := range from.StoppedIDs {
			if _, dup := byID[id]; !dup {
				byID[id] = &pending{stopped: true, carried: true}
				seen = append(seen, id)
			}
		}
	}
	// lastID is the message id of the last assistant record carrying one,
	// usable or not: every other message has a different id after it.
	var lastID string
	// pos is the offset of the next line to read, lineEnd the end of the last
	// newline-terminated one.
	pos, lineEnd := res.From, res.From

	r := bufio.NewReader(f)
	for {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		start := pos
		line, readErr := r.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return Result{}, readErr
		}
		pos += int64(len(line))
		if len(line) > 0 && line[len(line)-1] == '\n' {
			lineEnd = pos
		}
		if len(bytes.TrimSpace(line)) > 0 {
			var rec record
			if err := json.Unmarshal(line, &rec); err != nil {
				res.Skipped++
			} else if rec.Type == "assistant" {
				if rec.Message == nil || rec.Message.ID == "" {
					res.Skipped++
				} else {
					id := rec.Message.ID
					lastID = id
					p, ok := byID[id]
					if !ok {
						p = &pending{first: start}
						byID[id] = p
						seen = append(seen, id)
					}
					// A synthetic record completes no message: no model wrote
					// it, so its stop_reason says nothing about the message's
					// other records.
					if rec.Message.stopped() && rec.Message.Model != syntheticModel {
						p.stopped = true
					}
					if rec.Message.Usage == nil || rec.Message.Model == syntheticModel {
						res.Skipped++
					} else {
						if p.winner == nil {
							order = append(order, id)
						}
						p.winner = &rec
					}
				}
			}
		}
		if readErr != nil {
			break
		}
	}

	next := lineEnd
	for _, id := range order {
		p := byID[id]
		if id == lastID && !p.stopped {
			res.Held = append(res.Held, MessageRef{SessionID: p.winner.SessionID, MessageID: id})
			next = min(next, p.first)
			continue
		}
		res.Rows = append(res.Rows, toRow(p.winner, opts))
	}
	res.Next = Resume{Offset: next, StoppedIDs: stoppedBefore(seen, byID, next)}
	if next > 0 {
		d, err := prefixDigest(f, next)
		if err != nil {
			return Result{}, err
		}
		res.Next.Digest = d
	}
	return res, nil
}

// resumable reports whether f is at least from.Offset bytes long and its bytes
// before from.Offset still have from.Digest. It detects a truncated file and
// one whose first or last resumeWindow bytes before the offset changed; an
// edit confined to the middle of a longer prefix that keeps its length passes.
// Telling a replaced file apart by its identity and modification time is the
// caller's, before it hands a Resume over.
func resumable(f *os.File, from Resume) (bool, error) {
	fi, err := f.Stat()
	if err != nil {
		return false, err
	}
	if fi.Size() < from.Offset {
		return false, nil
	}
	d, err := prefixDigest(f, from.Offset)
	if err != nil {
		return false, err
	}
	return d == from.Digest, nil
}

// prefixDigest is the Resume.Digest of f's first n bytes. It reads at most
// 2*resumeWindow bytes however long the prefix is, so it covers the prefix's
// length and both its ends and nothing between them.
func prefixDigest(f *os.File, n int64) (string, error) {
	h := sha256.New()
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(n)) // #nosec G115 -- n is a file offset, never negative
	h.Write(size[:])
	w := min(n, resumeWindow)
	if _, err := io.Copy(h, io.NewSectionReader(f, 0, w)); err != nil {
		return "", err
	}
	if _, err := io.Copy(h, io.NewSectionReader(f, n-w, w)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func toRow(rec *record, opts Options) Row {
	m := rec.Message
	u := m.Usage
	row := Row{
		Harness:         Harness,
		HarnessVersion:  rec.Version,
		SessionID:       rec.SessionID,
		MessageID:       m.ID,
		Model:           m.Model,
		InputTokens:     u.InputTokens,
		OutputTokens:    u.OutputTokens,
		CacheReadTokens: u.CacheReadInputTokens,
		IsSidechain:     rec.IsSidechain,
		Entrypoint:      rec.Entrypoint,
		Cwd:             rec.Cwd,
		GitBranch:       rec.GitBranch,
		AgtkVersion:     opts.AgtkVersion,
	}
	if ts, err := time.Parse(time.RFC3339Nano, rec.Timestamp); err == nil {
		row.Timestamp = ts.UTC()
	}
	if u.OutputTokensDetails != nil {
		row.ThinkingTokens = u.OutputTokensDetails.ThinkingTokens
	}
	if u.CacheCreation != nil {
		row.CacheWrite5mTokens = u.CacheCreation.Ephemeral5m
		row.CacheWrite1hTokens = u.CacheCreation.Ephemeral1h
	}
	return row
}
