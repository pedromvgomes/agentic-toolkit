package tests

import (
	"context"
	"fmt"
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
		"stopped_before_usage.jsonl", "trailing_held.jsonl", "tokens.jsonl", "trailing_stopped.jsonl", "trailing_absent_stop.jsonl")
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

// assistantLine is one assistant record of message id, carrying a stop_reason
// when stop is set and usage when usable is.
func assistantLine(id string, stop, usable bool) string {
	reason := "null"
	if stop {
		reason = `"end_turn"`
	}
	u := ""
	if usable {
		u = `,"usage":{"input_tokens":1,"output_tokens":2}`
	}
	return `{"type":"assistant","sessionId":"sess-1","timestamp":"2026-10-10T06:42:50.000Z","message":{"id":"` + id +
		`","model":"claude-opus-5-5","stop_reason":` + reason + u + "}}\n"
}

// pushInSteps writes each step's lines appended to the ones before, parses
// each from the Next of the parse before, and returns the rows the resumed
// parses staged, keeping the first row of each message id, and the last parse.
func pushInSteps(t *testing.T, path string, steps ...[]string) (staged, usage.Result) {
	t.Helper()
	var got staged
	var next usage.Resume
	var last usage.Result
	body := ""
	for _, step := range steps {
		body += strings.Join(step, "")
		writeTranscript(t, path, body)
		last = parseFrom(t, path, next)
		if last.From != next.Offset {
			t.Fatalf("parse started at %d, want the resume point %d", last.From, next.Offset)
		}
		got.add(last.Rows)
		next = last.Next
	}
	return got, last
}

func TestAStopBeforeTheResumePointCountsForTheMessagesLaterUsage(t *testing.T) {
	cases := map[string][][]string{
		"adjacent": {
			{assistantLine("msg_a", true, false)},
			{assistantLine("msg_a", false, true)},
		},
		"with a message between": {
			{assistantLine("msg_a", true, false), assistantLine("msg_b", false, true)},
			{assistantLine("msg_a", false, true)},
		},
		"with a message pushed between": {
			{assistantLine("msg_a", true, false)},
			{assistantLine("msg_b", false, true)},
			{assistantLine("msg_a", false, true)},
		},
	}
	for name, steps := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "t.jsonl")
			got, last := pushInSteps(t, path, steps...)
			if last.From == 0 {
				t.Fatal("the last parse started at byte zero, want it resumed")
			}
			whole, err := usage.ParseFile(path, opts)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.rows, whole.Rows) {
				t.Errorf("resumed parses staged %+v, a whole parse yields %+v", got.rows, whole.Rows)
			}
			if !reflect.DeepEqual(last.Held, whole.Held) {
				t.Errorf("resumed parse held %v, a whole parse holds %v", last.Held, whole.Held)
			}
		})
	}
}

func TestNextCarriesTheMessagesStoppedWithoutUsage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	writeTranscript(t, path, assistantLine("msg_a", true, false)+assistantLine("msg_b", false, true)+assistantLine("msg_c", true, true))
	res := parseFrom(t, path, usage.Resume{})
	if want := []string{"msg_a"}; !reflect.DeepEqual(res.Next.StoppedIDs, want) {
		t.Errorf("StoppedIDs = %v, want %v", res.Next.StoppedIDs, want)
	}
}

func TestTooManyStoppedMessagesEvictTheOldestAndNextStillAdvances(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	head := assistantLine("msg_first", true, true)
	var stops, kept []string
	for i := range usage.MaxStoppedIDs + 1 {
		id := fmt.Sprintf("msg_%d", i)
		stops = append(stops, assistantLine(id, true, false))
		if i > 0 {
			kept = append(kept, id)
		}
	}
	body := head + strings.Join(stops, "")
	writeTranscript(t, path, body)
	res := parseFrom(t, path, usage.Resume{})
	if res.Next.Offset != int64(len(body)) {
		t.Errorf("Next.Offset = %d, want %d, the end of the file", res.Next.Offset, len(body))
	}
	if !reflect.DeepEqual(res.Next.StoppedIDs, kept) {
		t.Errorf("StoppedIDs = %v, want the newest %d stopped ids %v", res.Next.StoppedIDs, usage.MaxStoppedIDs, kept)
	}

	var steps [][]string
	steps = append(steps, append([]string{head}, stops...))
	for i := range usage.MaxStoppedIDs + 1 {
		steps = append(steps, []string{assistantLine(fmt.Sprintf("msg_%d", i), false, true)})
	}
	got, _ := pushInSteps(t, path, steps...)
	whole, err := usage.ParseFile(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.rows, whole.Rows) {
		t.Errorf("resumed parses staged %d rows, a whole parse yields %d", len(got.rows), len(whole.Rows))
	}
}

// syntheticLine is one assistant record of message id that Claude Code wrote
// itself: the synthetic model, a stop_reason and usage.
func syntheticLine(id string) string {
	return `{"type":"assistant","sessionId":"sess-1","timestamp":"2026-10-10T06:42:50.000Z","message":{"id":"` + id +
		`","model":"<synthetic>","stop_reason":"end_turn","usage":{"input_tokens":0,"output_tokens":0}}}` + "\n"
}

func TestNextReachesTheEndPastMoreSyntheticStopsThanTheBound(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	var steps [][]string
	n := 0
	for s := range 4 {
		var step []string
		for range usage.MaxStoppedIDs/2 + 1 {
			step = append(step, syntheticLine(fmt.Sprintf("msg_syn_%d", n)))
			n++
		}
		step = append(step, assistantLine(fmt.Sprintf("msg_real_%d", s), true, true))
		steps = append(steps, step)
	}
	got, last := pushInSteps(t, path, steps...)

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if last.Next.Offset != fi.Size() {
		t.Errorf("Next.Offset = %d, want %d, the end of the file", last.Next.Offset, fi.Size())
	}
	if last.From == 0 {
		t.Error("the last parse started at byte zero, want it resumed")
	}
	if len(last.Rows) != 1 || last.Rows[0].MessageID != "msg_real_3" {
		t.Errorf("the last parse yielded %+v, want only the appended message msg_real_3", last.Rows)
	}
	whole, err := usage.ParseFile(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.rows, whole.Rows) {
		t.Errorf("resumed parses staged %+v, a whole parse yields %+v", got.rows, whole.Rows)
	}
}

func TestAResumePointCarryingTooManyStoppedMessagesIsParsedWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	writeTranscript(t, path, strings.Join(growingTranscript(t, "tokens.jsonl"), ""))
	next := parseFrom(t, path, usage.Resume{}).Next
	next.StoppedIDs = make([]string, usage.MaxStoppedIDs+1)
	res := parseFrom(t, path, next)
	if res.From != 0 {
		t.Errorf("From = %d with a resume point over the stopped-id bound, want 0", res.From)
	}
	wantResult(t, path, res)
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

func TestNextDoesNotCarryAStoppedMessageOfTheTornFinalLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	complete := assistantLine("msg_a", true, true)
	torn := strings.TrimSuffix(assistantLine("msg_b", true, false), "\n")
	writeTranscript(t, path, complete+torn)
	res := parseFrom(t, path, usage.Resume{})
	if res.Next.Offset != int64(len(complete)) {
		t.Errorf("Next.Offset = %d, want %d, the end of the last whole line", res.Next.Offset, len(complete))
	}
	if len(res.Next.StoppedIDs) != 0 {
		t.Errorf("StoppedIDs = %v, want none: msg_b starts at Next and is read again", res.Next.StoppedIDs)
	}
}

func TestAResumeAtByteZeroCarriesNoStoppedIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	writeTranscript(t, path, assistantLine("msg_a", true, true))
	res := parseFrom(t, path, usage.Resume{StoppedIDs: []string{"msg_carried"}})
	if res.From != 0 {
		t.Errorf("From = %d, want 0", res.From)
	}
	if len(res.Next.StoppedIDs) != 0 {
		t.Errorf("StoppedIDs = %v, want none: a parse from byte zero starts with no stopped ids", res.Next.StoppedIDs)
	}
}

func TestNextHasNoDigestWhenNothingWasRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	writeTranscript(t, path, strings.TrimSuffix(assistantLine("msg_a", true, true), "\n"))
	res := parseFrom(t, path, usage.Resume{})
	if res.Next.Offset != 0 || res.Next.Digest != "" {
		t.Errorf("Next = %+v, want the zero Resume for a file with no whole line", res.Next)
	}
}
