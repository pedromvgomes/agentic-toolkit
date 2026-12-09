package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

func TestRecentTranscriptsJudgesEachTranscriptByItsOwnTime(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	since := now.Add(-pushRecent)
	old := now.Add(-30 * 24 * time.Hour)

	write := func(rel string, mod time.Time) string {
		path := filepath.Join(root, "projects", rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
		return path
	}
	recent := write("-recent/a.jsonl", now.Add(-time.Hour))
	write("-recent/stale.jsonl", old)
	continued := write("-continued/b.jsonl", now.Add(-2*time.Hour))
	write("-ancient/c.jsonl", old)
	// Directory times are set last: writing a file moves its directory's time.
	for dir, mod := range map[string]time.Time{"-recent": now, "-continued": old, "-ancient": old} {
		if err := os.Chtimes(filepath.Join(root, "projects", dir), mod, mod); err != nil {
			t.Fatal(err)
		}
	}

	got := recentTranscripts(context.Background(), []string{root}, since)
	if len(got) != 2 || got[0] != recent || got[1] != continued {
		t.Errorf("recentTranscripts = %v, want [%s %s]", got, recent, continued)
	}
}

func TestRecentTranscriptsStopsWhenTheContextHasEnded(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "-p", "a.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := recentTranscripts(ctx, []string{root}, time.Time{}); len(got) != 0 {
		t.Errorf("recentTranscripts under an ended context = %v, want none", got)
	}
}

func TestReadUntilDoneReturnsWhenTheContextEndsOnAnOpenPipe(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	finished := make(chan error, 1)
	go func() {
		_, err := readUntilDone(ctx, pr, 1024)
		finished <- err
	}()
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("readUntilDone returned no error on an expired context")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("readUntilDone blocked on a pipe that never closes")
	}
}

func TestReadUntilDoneReadsAClosedStream(t *testing.T) {
	raw, err := readUntilDone(context.Background(), strings.NewReader("abcdef"), 4)
	if err != nil || string(raw) != "abcd" {
		t.Fatalf("readUntilDone = %q, %v; want %q", raw, err, "abcd")
	}
}

func TestFirstCwdMatchesTheCwdOfTheFirstRowParseFileEmits(t *testing.T) {
	usageLine := func(id, cwd, stop string) string {
		return `{"type":"assistant","cwd":"` + cwd + `","message":{"id":"` + id + `","model":"m","stop_reason":` + stop + `,"usage":{"input_tokens":1}}}` + "\n"
	}
	cases := map[string]struct{ body, want string }{
		"stopped":                {usageLine("a", "/one", `"end_turn"`), "/one"},
		"followed by another":    {usageLine("a", "/one", `null`) + usageLine("b", "/two", `null`), "/one"},
		"final unstopped held":   {usageLine("a", "/one", `null`), ""},
		"skips rows with no cwd": {usageLine("a", "", `"end_turn"`) + usageLine("b", "/two", `"end_turn"`), "/two"},
		"skips a torn line":      {"{not json\n" + usageLine("a", "/one", `"end_turn"`), "/one"},
		"empty":                  {"", ""},
		"split id, stop on an earlier record": {
			usageLine("a", "", `"end_turn"`) + usageLine("b", "/two", `null`) + usageLine("a", "/one", `null`) + usageLine("c", "/three", `null`), "/one"},
		"split id, last record's cwd wins": {
			usageLine("a", "/early", `null`) + usageLine("b", "", `null`) + usageLine("a", "/late", `"end_turn"`), "/late"},
		"split id, stop on a later record": {
			usageLine("a", "/one", `null`) + usageLine("b", "/two", `null`) + usageLine("a", "/one", `"end_turn"`) + usageLine("b", "/two", `null`), "/one"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "t.jsonl")
			if err := os.WriteFile(path, []byte(c.body), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := firstCwd(context.Background(), path)
			if err != nil || got != c.want {
				t.Errorf("firstCwd = %q, %v; want %q", got, err, c.want)
			}
		})
	}
}

func TestAllStagesASessionWhoseOnlyRecentFileIsASubagent(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	old := now.Add(-8 * 24 * time.Hour)

	mainPath := filepath.Join(root, "projects", "-p", "s.jsonl")
	sub := filepath.Join(root, "projects", "-p", "s", subagentsDir, "agent-1.jsonl")
	for path, mod := range map[string]time.Time{mainPath: old, sub: now.Add(-time.Hour)} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}

	got := recentTranscripts(context.Background(), []string{root}, now.Add(-pushRecent))
	if len(got) != 1 || got[0] != mainPath {
		t.Errorf("recentTranscripts = %v, want [%s]", got, mainPath)
	}
}

// stagingSession writes a session of a main transcript and one subagent
// transcript, each holding one finished row, and returns a pusher over a fresh
// state directory and the session's main transcript.
func stagingSession(t *testing.T) (*pusher, string) {
	t.Helper()
	root := t.TempDir()
	mainPath := filepath.Join(root, "projects", "-p", "s.jsonl")
	sub := filepath.Join(root, "projects", "-p", "s", subagentsDir, "agent-1.jsonl")
	for path, id := range map[string]string{mainPath: "a", sub: "b"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		line := `{"type":"assistant","sessionId":"s","cwd":"` + root + `","message":{"id":"` + id + `","model":"m","stop_reason":"end_turn","usage":{"input_tokens":1}}}` + "\n"
		if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := usagestate.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := &pusher{
		lookup: func(string) (string, bool) { return "", false },
		env:    &Env{Stdout: io.Discard, Stderr: &bytes.Buffer{}},
		store:  store,
	}
	return p, mainPath
}

func TestStagingASessionWhoseContextHasEndedStagesAndStampsNothing(t *testing.T) {
	p, mainPath := stagingSession(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	n, _, _, err := p.stageSession(ctx, mainPath, map[string]usagestate.ScanRecord{}, usage.Options{})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if n != 0 {
		t.Errorf("staged %d rows, want 0", n)
	}
	stamps, err := p.store.ScanStamps()
	if err != nil {
		t.Fatal(err)
	}
	if len(stamps) != 0 {
		t.Errorf("stamped %v, want nothing, so a later run parses every file", stamps)
	}
	pending, err := p.store.Pending()
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Errorf("pending = %d batches, want 0", len(pending))
	}
}

func TestStagingASessionUnderALiveContextStagesAndStampsEveryFile(t *testing.T) {
	p, mainPath := stagingSession(t)

	n, _, _, err := p.stageSession(context.Background(), mainPath, map[string]usagestate.ScanRecord{}, usage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("staged %d rows, want 2", n)
	}
	stamps, err := p.store.ScanStamps()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range sessionFiles(mainPath) {
		if _, ok := stamps[f]; !ok {
			t.Errorf("%s was not stamped", f)
		}
	}
}

func TestAFullOutboxLeavesNoFlushStampSoTheNextMinIntervalRunIsNotSkipped(t *testing.T) {
	p, _ := stagingSession(t)
	p.opts = pushOptions{all: true}
	p.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

	res := p.send(context.Background(), usagetoken.Token{}, staging{outboxFull: true})
	if !errors.Is(res.err, usagestate.ErrOutboxFull) || res.code != pushExitDelivery {
		t.Errorf("send with a full Outbox = %+v, want the delivery code with ErrOutboxFull", res)
	}
	st, err := p.store.FlushState()
	if err != nil {
		t.Fatal(err)
	}
	if !st.LastFlush.IsZero() {
		t.Errorf("LastFlush = %s after a run that left rows unstaged, want none", st.LastFlush)
	}

	res = p.send(context.Background(), usagetoken.Token{}, staging{})
	if res.err != nil {
		t.Errorf("send with nothing pending = %+v, want success", res)
	}
	if st, err = p.store.FlushState(); err != nil || st.LastFlush.IsZero() {
		t.Errorf("FlushState after a complete drain = %+v, %v, want LastFlush stamped", st, err)
	}
}

// endsOnErrCall is a context that reports context.Canceled from the nth call
// of Err on, so it ends at a chosen check rather than at a chosen time.
type endsOnErrCall struct {
	context.Context
	n, calls int
}

func (c *endsOnErrCall) Err() error {
	c.calls++
	if c.calls >= c.n {
		return context.Canceled
	}
	return nil
}

func TestAHookWhoseContextEndsMidParseLeavesNoFlushStampSoTheNextMinIntervalRunIsNotSkipped(t *testing.T) {
	p, mainPath := stagingSession(t)
	p.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	p.opts = pushOptions{hook: true}
	p.hookTranscript = mainPath
	// The first check is stage's own before the session; the second is the
	// parse's before the main transcript's first line.
	ctx := &endsOnErrCall{Context: context.Background(), n: 2}

	st, res, ok := p.stage(ctx)
	if !ok {
		t.Fatalf("stage = %+v", res)
	}
	if !st.cut || st.staged != 0 {
		t.Errorf("stage = %+v, want nothing staged and the staging cut", st)
	}
	res = p.send(ctx, usagetoken.Token{}, st)
	if res.code != 0 || res.err != nil {
		t.Errorf("send = %+v, want success", res)
	}
	fs, err := p.store.FlushState()
	if err != nil {
		t.Fatal(err)
	}
	if !fs.LastFlush.IsZero() {
		t.Errorf("LastFlush = %s after a hook that staged none of its session, want none", fs.LastFlush)
	}
}

func TestAnAllRunCutShortWhileLookingForSessionsLeavesNoFlushStamp(t *testing.T) {
	p, _ := stagingSession(t)
	p.now = time.Now
	p.opts = pushOptions{all: true}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	st, res, ok := p.stage(ctx)
	if !ok {
		t.Fatalf("stage = %+v", res)
	}
	if !st.cut {
		t.Errorf("stage = %+v, want the staging cut", st)
	}
	p.send(ctx, usagetoken.Token{}, st)
	if fs, err := p.store.FlushState(); err != nil || !fs.LastFlush.IsZero() {
		t.Errorf("FlushState = %+v, %v, want no LastFlush", fs, err)
	}
}

func TestARowTooLargeForTheOutboxEndsASessionRunWithTheRejectedCode(t *testing.T) {
	root := t.TempDir()
	mainPath := filepath.Join(root, "projects", "-p", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(mainPath), 0o755); err != nil {
		t.Fatal(err)
	}
	branch := strings.Repeat("x", 33<<20)
	line := `{"type":"assistant","sessionId":"s","cwd":"` + root + `","gitBranch":"` + branch + `","message":{"id":"big","model":"m","stop_reason":"end_turn","usage":{"input_tokens":1}}}` + "\n"
	if err := os.WriteFile(mainPath, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	store, err := usagestate.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	p := &pusher{
		opts:   pushOptions{session: mainPath},
		lookup: func(string) (string, bool) { return "", false },
		now:    func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
		env:    &Env{Stdout: io.Discard, Stderr: &bytes.Buffer{}},
		store:  store,
	}

	st, res, ok := p.stage(context.Background())
	if !ok {
		t.Fatalf("stage = %+v", res)
	}
	if st.rejected != 1 || st.staged != 0 {
		t.Errorf("stage = %+v, want the one row rejected and none staged", st)
	}
	res = p.send(context.Background(), usagetoken.Token{}, st)
	if res.code != pushExitRejected || res.err == nil || !strings.Contains(res.err.Error(), "rejected.log") {
		t.Errorf("send = %+v, want the rejected code naming rejected.log", res)
	}
	logged, err := os.ReadFile(filepath.Join(stateDir, "rejected.log"))
	if err != nil || !strings.Contains(string(logged), `"big"`) {
		t.Errorf("rejected.log = %q, %v, want the oversized row logged", logged, err)
	}
}

// assistantLine is a finished assistant record of message id, carrying cwd
// when it is not empty.
func assistantLine(id, cwd string) string {
	cwdField := ""
	if cwd != "" {
		cwdField = `"cwd":"` + cwd + `",`
	}
	return `{"type":"assistant","sessionId":"s",` + cwdField + `"message":{"id":"` + id + `","model":"m","stop_reason":"end_turn","usage":{"input_tokens":1}}}` + "\n"
}

func appendLine(t *testing.T, path, line string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(line); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// stageAgain stages the session at mainPath with the scan records p's store
// holds, as a later run does.
func stageAgain(t *testing.T, p *pusher, mainPath string) int {
	t.Helper()
	recs, err := p.store.ScanRecords()
	if err != nil {
		t.Fatal(err)
	}
	n, _, _, err := p.stageSession(context.Background(), mainPath, recs, usage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// pendingRows returns every row pending in p's Outbox, keyed by message id.
func pendingRows(t *testing.T, p *pusher) map[string]usage.Row {
	t.Helper()
	batches, err := p.store.Pending()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]usage.Row{}
	for _, b := range batches {
		for _, r := range b.Rows {
			out[r.MessageID] = r
		}
	}
	return out
}

func TestEachFileOfASessionRecordsItsOwnResumePointAtItsEnd(t *testing.T) {
	p, mainPath := stagingSession(t)
	sub := sessionFiles(mainPath)[1]
	appendLine(t, sub, assistantLine("b2", ""))

	if n := stageAgain(t, p, mainPath); n != 3 {
		t.Fatalf("staged %d rows, want 3", n)
	}
	recs, err := p.store.ScanRecords()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{mainPath, sub} {
		fi, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		if got := recs[f].Resume.Offset; got != fi.Size() {
			t.Errorf("%s resume offset = %d, want its size %d", f, got, fi.Size())
		}
	}
}

func TestAnAppendedTranscriptStagesOnlyItsNewRowsUnderTheSessionIdentity(t *testing.T) {
	p, mainPath := stagingSession(t)
	stageAgain(t, p, mainPath)
	project := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(mainPath))))

	appendLine(t, mainPath, assistantLine("a2", "/elsewhere/other"))
	if n := stageAgain(t, p, mainPath); n != 1 {
		t.Fatalf("staged %d rows after an append, want 1", n)
	}
	row, ok := pendingRows(t, p)["a2"]
	if !ok {
		t.Fatal("the appended row is not pending")
	}
	if row.Project == nil || *row.Project != project {
		t.Errorf("appended row's Project = %v, want %q, the session's first record's", row.Project, project)
	}
}

func TestAResumedFileTakesTheSessionCwdFromItsFirstRowWhenTheMainTranscriptNamesNone(t *testing.T) {
	p, mainPath := stagingSession(t)
	sub := sessionFiles(mainPath)[1]
	if err := os.WriteFile(mainPath, []byte(assistantLine("a", "")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sub, []byte(assistantLine("b", "/first/proj")), 0o600); err != nil {
		t.Fatal(err)
	}
	stageAgain(t, p, mainPath)

	appendLine(t, sub, assistantLine("b2", "/second/other"))
	if n := stageAgain(t, p, mainPath); n != 1 {
		t.Fatalf("staged %d rows after an append, want 1", n)
	}
	row := pendingRows(t, p)["b2"]
	if row.Project == nil || *row.Project != "proj" {
		t.Errorf("appended row's Project = %v, want %q, the subagent's first row's", row.Project, "proj")
	}
}

func TestAReplacedTranscriptIsStagedWhole(t *testing.T) {
	p, mainPath := stagingSession(t)
	stageAgain(t, p, mainPath)
	cwd := filepath.Dir(filepath.Dir(filepath.Dir(mainPath)))

	// "z" replaces "a" in a line of the same length, so only the bytes before
	// the recorded resume point tell the files apart.
	if err := os.WriteFile(mainPath, []byte(assistantLine("z", cwd)+assistantLine("y", cwd)), 0o600); err != nil {
		t.Fatal(err)
	}
	if n := stageAgain(t, p, mainPath); n != 2 {
		t.Errorf("staged %d rows from a replaced transcript, want 2", n)
	}
}

func TestATruncatedTranscriptIsStagedWhole(t *testing.T) {
	p, mainPath := stagingSession(t)
	cwd := filepath.Dir(filepath.Dir(filepath.Dir(mainPath)))
	if err := os.WriteFile(mainPath, []byte(assistantLine("a", cwd)+assistantLine("a2", cwd)), 0o600); err != nil {
		t.Fatal(err)
	}
	stageAgain(t, p, mainPath)

	if err := os.WriteFile(mainPath, []byte(assistantLine("x", cwd)), 0o600); err != nil {
		t.Fatal(err)
	}
	if n := stageAgain(t, p, mainPath); n != 1 {
		t.Errorf("staged %d rows from a truncated transcript, want 1", n)
	}
}

// fillerLines is n bytes or more of transcript lines that yield no row.
func fillerLines(n int) string {
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(`{"type":"user","message":{"content":"filler"}}` + "\n")
	}
	return b.String()
}

// middleRowTranscript is a transcript whose one row, id, lies far enough from
// either end that the resume digest covers none of its bytes.
func middleRowTranscript(id, cwd string) string {
	return fillerLines(3*4096) + assistantLine(id, cwd) + fillerLines(3*4096)
}

// stagedMiddleRow writes middleRowTranscript("m") over the session's main
// transcript, stages the session, and returns the main transcript's path and
// cwd.
func stagedMiddleRow(t *testing.T, p *pusher, mainPath string) string {
	t.Helper()
	cwd := filepath.Dir(filepath.Dir(filepath.Dir(mainPath)))
	if err := os.WriteFile(mainPath, []byte(middleRowTranscript("m", cwd)), 0o600); err != nil {
		t.Fatal(err)
	}
	stageAgain(t, p, mainPath)
	return cwd
}

// shiftModTime moves path's modification time by d.
func shiftModTime(t *testing.T, path string, d time.Duration) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	mod := fi.ModTime().Add(d)
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

// editInPlace rewrites path under its own inode with content.
func editInPlace(t *testing.T, path, content string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte(content), 0); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestATranscriptRenamedOverBySameSizeContentIsStagedWhole(t *testing.T) {
	p, mainPath := stagingSession(t)
	cwd := stagedMiddleRow(t, p, mainPath)

	tmp := mainPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(middleRowTranscript("n", cwd)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, mainPath); err != nil {
		t.Fatal(err)
	}
	shiftModTime(t, mainPath, time.Second)

	if n := stageAgain(t, p, mainPath); n != 1 {
		t.Errorf("staged %d rows from a transcript renamed over, want 1", n)
	}
	if _, ok := pendingRows(t, p)["n"]; !ok {
		t.Error("the row of the replacing file is not pending")
	}
}

func TestATranscriptGrownUnderItsOwnInodeResumesFromItsRecordedPoint(t *testing.T) {
	p, mainPath := stagingSession(t)
	cwd := stagedMiddleRow(t, p, mainPath)

	// The edit lies between the ends the digest covers, so a row of it is
	// staged only by a parse that does not resume.
	editInPlace(t, mainPath, middleRowTranscript("n", cwd))
	appendLine(t, mainPath, assistantLine("a2", cwd))
	shiftModTime(t, mainPath, time.Second)

	if n := stageAgain(t, p, mainPath); n != 1 {
		t.Fatalf("staged %d rows after an append, want 1", n)
	}
	if _, ok := pendingRows(t, p)["a2"]; !ok {
		t.Error("the appended row is not pending")
	}
}

func TestAScanRecordWithoutAFileIdentityIsParsedWholeOnceAndRecordsIt(t *testing.T) {
	p, mainPath := stagingSession(t)
	cwd := stagedMiddleRow(t, p, mainPath)
	recs, err := p.store.ScanRecords()
	if err != nil {
		t.Fatal(err)
	}
	for f, rec := range recs {
		rec.Stamp.Dev, rec.Stamp.Ino = 0, 0
		recs[f] = rec
	}

	editInPlace(t, mainPath, middleRowTranscript("n", cwd))
	shiftModTime(t, mainPath, time.Second)
	n, _, _, err := p.stageSession(context.Background(), mainPath, recs, usage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("staged %d rows from a file with no recorded identity, want 1", n)
	}

	after, err := p.store.ScanRecords()
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(mainPath)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := after[mainPath].Stamp, usagestate.StampOf(fi); got.Ino == 0 || got != want {
		t.Errorf("recorded stamp = %+v, want %+v with the file's identity", got, want)
	}
}

func TestATranscriptWhoseModTimeWentBackIsStagedWhole(t *testing.T) {
	p, mainPath := stagingSession(t)
	cwd := stagedMiddleRow(t, p, mainPath)

	editInPlace(t, mainPath, middleRowTranscript("n", cwd))
	shiftModTime(t, mainPath, -time.Hour)

	if n := stageAgain(t, p, mainPath); n != 1 {
		t.Errorf("staged %d rows from a transcript whose modification time went back, want 1", n)
	}
	if _, ok := pendingRows(t, p)["n"]; !ok {
		t.Error("the edited row is not pending")
	}
}
