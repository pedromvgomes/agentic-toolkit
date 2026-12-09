package tests

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
)

// growingTranscript concatenates the named fixtures, each message id prefixed
// with its fixture's name so ids stay distinct, and returns its lines.
func growingTranscript(t *testing.T, names ...string) []string {
	t.Helper()
	var lines []string
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		prefix := strings.TrimSuffix(name, ".jsonl") + "_"
		body := strings.ReplaceAll(string(raw), `"id":"`, `"id":"`+prefix)
		if !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		lines = append(lines, strings.SplitAfter(strings.TrimSuffix(body, "\n"), "\n")...)
		lines[len(lines)-1] += "\n"
	}
	return lines
}

// staged keeps the first row recorded for each message id, in recording
// order, as the Ledger does.
type staged struct {
	seen map[string]bool
	rows []usage.Row
}

func (s *staged) add(rows []usage.Row) {
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	for _, r := range rows {
		if !s.seen[r.MessageID] {
			s.seen[r.MessageID] = true
			s.rows = append(s.rows, r)
		}
	}
}

func writeTranscript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func parseFrom(t *testing.T, path string, from usage.Resume) usage.Result {
	t.Helper()
	res, err := usage.ParseFileFrom(context.Background(), path, opts, from)
	if err != nil {
		t.Fatalf("ParseFileFrom(%s, %+v): %v", path, from, err)
	}
	return res
}

func TestParsesResumedAtEachNextStageTheRowsOfWholeParsesAtEveryPrefix(t *testing.T) {
	lines := growingTranscript(t,
		"split.jsonl", "followed.jsonl", "ignored.jsonl", "skipped.jsonl",
		"trailing_held.jsonl", "tokens.jsonl", "trailing_stopped.jsonl", "trailing_absent_stop.jsonl")
	path := filepath.Join(t.TempDir(), "t.jsonl")

	var whole, resumed staged
	var next usage.Resume
	resumedAny := false
	body := ""
	step := func(content string) {
		t.Helper()
		writeTranscript(t, path, content)
		w, err := usage.ParseFile(path, opts)
		if err != nil {
			t.Fatal(err)
		}
		whole.add(w.Rows)
		r := parseFrom(t, path, next)
		if r.From != next.Offset {
			t.Fatalf("after %d bytes: parse started at %d, want the resume point %d", len(content), r.From, next.Offset)
		}
		resumedAny = resumedAny || r.From > 0
		resumed.add(r.Rows)
		next = r.Next
		if !reflect.DeepEqual(resumed.rows, whole.rows) {
			t.Fatalf("after %d bytes: resumed parses staged %+v, whole parses %+v", len(content), resumed.rows, whole.rows)
		}
		if !reflect.DeepEqual(r.Held, w.Held) {
			t.Fatalf("after %d bytes: resumed parse held %v, whole parse %v", len(content), r.Held, w.Held)
		}
	}
	for _, line := range lines {
		step(body + line[:len(line)/2])
		body += line
		step(body)
	}
	if !resumedAny {
		t.Fatal("no parse started past byte zero")
	}

	final, err := usage.ParseFile(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(resumed.rows, final.Rows) {
		t.Errorf("resumed parses staged %+v, one whole parse yields %+v", resumed.rows, final.Rows)
	}
}

func TestNextStopsAtTheFirstLineOfAHeldMessage(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "trailing_held.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	first := strings.SplitAfter(string(raw), "\n")[0]
	res := parse(t, "trailing_held.jsonl")
	if len(res.Held) != 1 {
		t.Fatalf("held = %v, want one message", res.Held)
	}
	if res.Next.Offset != int64(len(first)) {
		t.Errorf("Next.Offset = %d, want %d, the start of the held message's first line", res.Next.Offset, len(first))
	}
}

func TestNextStopsBeforeATornFinalLine(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "tokens.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(raw), "\n")
	path := filepath.Join(t.TempDir(), "t.jsonl")
	writeTranscript(t, path, lines[0]+lines[1][:len(lines[1])/2])
	res := parseFrom(t, path, usage.Resume{})
	if res.Next.Offset != int64(len(lines[0])) {
		t.Errorf("Next.Offset = %d, want %d, the end of the last whole line", res.Next.Offset, len(lines[0]))
	}
}

func TestATruncatedTranscriptIsParsedWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	lines := growingTranscript(t, "tokens.jsonl", "split.jsonl")
	writeTranscript(t, path, strings.Join(lines, ""))
	next := parseFrom(t, path, usage.Resume{}).Next
	if next.Offset == 0 {
		t.Fatal("Next.Offset = 0, want a resume point past byte zero")
	}

	writeTranscript(t, path, lines[0])
	res := parseFrom(t, path, next)
	if res.From != 0 {
		t.Errorf("From = %d over a truncated transcript, want 0", res.From)
	}
	wantResult(t, path, res)
}

func TestAReplacedTranscriptAtLeastAsLongIsParsedWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	writeTranscript(t, path, strings.Join(growingTranscript(t, "tokens.jsonl"), ""))
	next := parseFrom(t, path, usage.Resume{}).Next

	writeTranscript(t, path, strings.Join(growingTranscript(t, "trailing_stopped.jsonl", "tokens.jsonl"), ""))
	res := parseFrom(t, path, next)
	if res.From != 0 {
		t.Errorf("From = %d over a replaced transcript, want 0", res.From)
	}
	wantResult(t, path, res)
}

func TestAResumePointWithAWrongDigestIsParsedWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	writeTranscript(t, path, strings.Join(growingTranscript(t, "tokens.jsonl"), ""))
	next := parseFrom(t, path, usage.Resume{}).Next
	next.Digest = ""
	res := parseFrom(t, path, next)
	if res.From != 0 {
		t.Errorf("From = %d with a resume point whose digest does not match, want 0", res.From)
	}
	wantResult(t, path, res)
}

func TestAnAppendedTranscriptResumesAtItsNext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	lines := growingTranscript(t, "tokens.jsonl", "trailing_stopped.jsonl")
	writeTranscript(t, path, strings.Join(lines[:2], ""))
	next := parseFrom(t, path, usage.Resume{}).Next

	writeTranscript(t, path, strings.Join(lines, ""))
	res := parseFrom(t, path, next)
	if res.From != next.Offset || res.From == 0 {
		t.Fatalf("From = %d, want the resume point %d", res.From, next.Offset)
	}
	var ids []string
	for _, r := range res.Rows {
		ids = append(ids, r.MessageID)
	}
	if want := []string{"trailing_stopped_msg_1", "trailing_stopped_msg_2"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("rows = %v, want only the appended messages %v", ids, want)
	}
}

// wantResult fails unless res holds the rows and held messages a parse of
// path from byte zero yields.
func wantResult(t *testing.T, path string, res usage.Result) {
	t.Helper()
	whole, err := usage.ParseFile(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Rows, whole.Rows) || !reflect.DeepEqual(res.Held, whole.Held) {
		t.Errorf("rows %+v held %v, want the whole parse's %+v held %v", res.Rows, res.Held, whole.Rows, whole.Held)
	}
}
