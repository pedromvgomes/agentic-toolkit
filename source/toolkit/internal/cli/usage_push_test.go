package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
			got, err := firstCwd(path)
			if err != nil || got != c.want {
				t.Errorf("firstCwd = %q, %v; want %q", got, err, c.want)
			}
		})
	}
}

func TestRecordCwdTakesTheFirstRecordWithACwdWhetherOrNotItIsARow(t *testing.T) {
	cases := map[string]struct{ body, want string }{
		"unstopped message": {`{"type":"assistant","cwd":"/one","message":{"id":"a","model":"m","stop_reason":null,"usage":{"input_tokens":1}}}` + "\n", "/one"},
		"non-assistant":     {`{"type":"user","cwd":"/one"}` + "\n" + `{"type":"user","cwd":"/two"}` + "\n", "/one"},
		"skips a torn line": {"{not json\n" + `{"type":"user","cwd":"/one"}` + "\n", "/one"},
		"no cwd":            {`{"type":"user"}` + "\n", ""},
		"empty":             {"", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "t.jsonl")
			if err := os.WriteFile(path, []byte(c.body), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := recordCwd(path)
			if err != nil || got != c.want {
				t.Errorf("recordCwd = %q, %v; want %q", got, err, c.want)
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
