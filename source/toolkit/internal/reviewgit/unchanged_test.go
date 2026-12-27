package reviewgit

import (
	"os"
	"path/filepath"
	"testing"
)

// Lines are unchanged when none was written and none between two of them was taken
// out, whatever happened around them. The change's own attributes and the reader's
// configuration hide no changed line, and what git cannot compare is not unchanged.
func TestUnchangedIsWhatNoCommitTouched(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet")
	gitIn(t, dir, "config", "user.email", "t@example.com")
	gitIn(t, dir, "config", "user.name", "t")
	gitIn(t, dir, "config", "diff.context", "9")
	write := func(files map[string]string) string {
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		gitIn(t, dir, "add", ".")
		gitIn(t, dir, "commit", "--quiet", "-m", "c")
		return gitIn(t, dir, "rev-parse", "HEAD")
	}
	body := "1\n2\n3\n4\n5\n6\n7\n8\n"
	base := write(map[string]string{"f": body, "same": body, ":(exclude)f": body})
	// Line 1 is new, 4 is rewritten as line 5, and 7 is gone between lines 7 and 8.
	after := "new\n1\n2\n3\nfour\n5\n6\n8\n"
	write(map[string]string{"f": after, ":(exclude)f": after, "added": body, ".gitattributes": "* binary\n"})
	for _, c := range []struct {
		base, path string
		start, end int64
		want       bool
	}{
		{base, "f", 1, 1, false}, {base, "f", 2, 4, true}, {base, "f", 4, 5, false}, {base, "f", 5, 6, false},
		{base, "f", 6, 7, true}, {base, "f", 7, 8, false}, {base, "f", 8, 8, true},
		{base, "same", 1, 8, true}, {base, ":(exclude)f", 5, 5, false}, {base, "added", 3, 3, false},
		{"", "same", 1, 1, false}, {"0123456789", "same", 1, 1, false}, {"--output=same", "same", 1, 1, false},
	} {
		if got := (Repo{Dir: dir}).Unchanged(c.base, c.path, c.start, c.end); got != c.want {
			t.Errorf("Unchanged(%q, %q, %d, %d) = %v, want %v", c.base, c.path, c.start, c.end, got, c.want)
		}
	}
}
