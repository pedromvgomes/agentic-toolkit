package reviewgit

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Lines are unchanged when none was written and none between or directly beside them was
// taken out, replaced or not, whatever happened further off and whichever directory git runs in. The change's own attributes and the reader's
// configuration hide no changed line, and what git cannot compare is not unchanged.
func TestUnchangedIsWhatNoCommitTouched(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet")
	gitIn(t, dir, "config", "user.email", "t@example.com")
	gitIn(t, dir, "config", "user.name", "t")
	gitIn(t, dir, "config", "diff.context", "9")
	gitIn(t, dir, "config", "diff.relative", "true")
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
	base := write(map[string]string{"f": body, "same": body, ":(exclude)f": body, "run": body, "gone": body})
	// Line 1 is new, 4 is rewritten as line 5, and 7 is gone between lines 7 and 8.
	after := "new\n1\n2\n3\nfour\n5\n6\n8\n"
	write(map[string]string{"f": after, ":(exclude)f": after, "added": body, "run": "1\nb\nc\nd\n5\n6\n7\n8\n", "gone": "1\n2\n4\n5\n6\n7\n8\n", ".gitattributes": "* binary\n"})
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		base, path string
		start, end int64
		want       bool
	}{
		{base, "f", 1, 1, false}, {base, "f", 2, 3, true}, {base, "f", 3, 4, false}, {base, "f", 4, 5, false}, {base, "f", 5, 6, false},
		{base, "f", 6, 6, false}, {base, "f", 6, 7, false}, {base, "f", 7, 8, false}, {base, "f", 8, 8, false},
		{base, "same", 1, 8, true}, {base, ":(exclude)f", 5, 5, false}, {base, "added", 3, 3, false},
		{base, "run", 4, 4, false}, {base, "run", 5, 5, false}, {base, "run", 6, 6, true},
		{base, "gone", 1, 1, true}, {base, "gone", 2, 2, false}, {base, "gone", 3, 3, false}, {base, "gone", 4, 4, true},
		{"", "same", 1, 1, false}, {"0123456789", "same", 1, 1, false}, {"--output=same", "same", 1, 1, false},
	} {
		for _, in := range []string{dir, sub} {
			if got := (Repo{Dir: in}).Unchanged(c.base, c.path, c.start, c.end); got != c.want {
				t.Errorf("in %s: Unchanged(%q, %q, %d, %d) = %v, want %v", in, c.base, c.path, c.start, c.end, got, c.want)
			}
		}
	}
}

// Everything that changed is named, and every changed line of a file placed, whatever the
// change's own .gitattributes and .gitmodules or the reader's configuration say, and
// whichever directory git runs in.
func TestAChangeCannotHideWhatItChanged(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet")
	for _, kv := range [][2]string{{"user.email", "t@example.com"}, {"user.name", "t"}, {"diff.relative", "true"},
		{"diff.ignoreSubmodules", "all"}, {"diff.renames", "copies"}, {"color.ui", "always"}} {
		gitIn(t, dir, "config", kv[0], kv[1])
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pin := func(sha string) string {
		gitIn(t, dir, "add", "--all", ".")
		gitIn(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+sha+",mod")
		gitIn(t, dir, "commit", "--quiet", "-m", "c")
		return gitIn(t, dir, "rev-parse", "HEAD")
	}
	write(".gitmodules", "[submodule \"mod\"]\n\tpath = mod\n\turl = ./mod\n\tignore = all\n")
	write("f*", "1\n2\n")
	write("fx", "1\n2\n")
	write("old", "a\nb\nc\n")
	base := pin(strings.Repeat("1", 40))
	write(".gitattributes", "* binary\n")
	write("f*", "1\ntwo\n")
	write("fx", "one\n2\n")
	if err := os.Rename(filepath.Join(dir, "old"), filepath.Join(dir, "new")); err != nil {
		t.Fatal(err)
	}
	pin(strings.Repeat("2", 40))
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{dir, sub} {
		r := Repo{Dir: in}
		files, err := r.ChangedSince(base)
		want := []string{".gitattributes", "f*", "fx", "mod", "new", "old"}
		if got := slices.Sorted(maps.Keys(files)); err != nil || !slices.Equal(got, want) {
			t.Errorf("in %s: the changed files are %q (%v), want %q", in, got, err, want)
		}
		for path, want := range map[string][]Hunk{"f*": {{First: 2, Added: 1, Removed: 1}}, "old": {{First: 0, Added: 0, Removed: 3}},
			"new": {{First: 1, Added: 3, Removed: 0}}, ".gitmodules": nil} {
			if got, err := r.ChangedLines(base, path); err != nil || !slices.Equal(got, want) {
				t.Errorf("in %s: %s changed at %v (%v), want %v", in, path, got, err, want)
			}
		}
		for _, none := range []string{"", strings.Repeat("a", 40), "--output=f"} {
			if _, err := r.ChangedLines(none, "f*"); err == nil {
				t.Errorf("in %s: the lines changed since %q were given", in, none)
			}
		}
	}
}
