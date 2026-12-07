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

func TestRecentTranscriptsSkipsProjectDirectoriesUntouchedSinceTheCutoff(t *testing.T) {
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
	skipped := write("-quiet/b.jsonl", now.Add(-time.Hour))
	write("-ancient/c.jsonl", old)
	// Directory times are set last: writing a file moves its directory's time.
	for dir, mod := range map[string]time.Time{"-recent": now, "-quiet": old, "-ancient": old} {
		if err := os.Chtimes(filepath.Join(root, "projects", dir), mod, mod); err != nil {
			t.Fatal(err)
		}
	}

	got := recentTranscripts([]string{root}, since)
	if len(got) != 1 || got[0] != recent {
		t.Errorf("recentTranscripts = %v, want only %s (not %s)", got, recent, skipped)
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
