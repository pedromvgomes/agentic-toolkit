package cli

import (
	"os"
	"path/filepath"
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
