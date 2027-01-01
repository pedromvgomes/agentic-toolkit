package reviewgit

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// commitFile commits a.go holding body in dir and returns the commit's sha.
func commitFile(t *testing.T, dir, body string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var out []byte
	for _, args := range [][]string{{"add", "-A"}, {"commit", "--quiet", "-m", "change"}, {"rev-parse", "HEAD"}} {
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		var err error
		if out, err = cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return strings.TrimSpace(string(out))
}

// A line belongs to the commit that wrote it, wherever later commits push it
// or move it, and a range belongs to every commit that wrote part of it.
func TestLineCommitsNamesWhoWroteEachLine(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "--quiet", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	const fixed = "return the caller its own value and nothing else\n"
	first := commitFile(t, dir, "one\ntwo\nthree\n")
	fix := commitFile(t, dir, "one\n"+fixed+"three\n")
	pushed := commitFile(t, dir, "zero\none\n"+fixed+"three\n")
	moved := commitFile(t, dir, "zero\none\nthree\n"+fixed)

	r := Repo{Dir: dir}
	for _, c := range []struct {
		name       string
		at         string
		path       string
		start, end int64
		want       []string
	}{
		{"the fixed line", fix, "a.go", 2, 2, []string{fix}},
		{"the fixed line pushed down", pushed, "a.go", 3, 3, []string{fix}},
		{"the fixed line moved", moved, "a.go", 4, 4, []string{fix}},
		{"a range over several commits", pushed, "a.go", 1, 3, []string{first, fix, pushed}},
		{"a range past the file's end", fix, "a.go", 3, 90, []string{first}},
		{"a line past the file's end", fix, "a.go", 90, 90, nil},
		{"a file the commit lacks", fix, "b.go", 1, 1, nil},
	} {
		got := slices.Sorted(maps.Keys(r.LineCommits(c.at, c.path, c.start, c.end)))
		slices.Sort(c.want)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s was written by %v, want %v", c.name, got, c.want)
		}
	}
}

// Git empties the file `--output` names as it reads its options, so a commit
// that reads as one names no commit and reaches no git that would.
func TestACommitThatReadsAsAnOptionTouchesNoFile(t *testing.T) {
	dir, kept := t.TempDir(), filepath.Join(t.TempDir(), "kept")
	if out, err := exec.Command("git", "init", "--quiet", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	head := commitFile(t, dir, "one\n")
	if err := os.WriteFile(kept, []byte("kept\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, option := Repo{Dir: dir}, "--output="+kept
	if got := r.LineCommits(option, "a.go", 1, 1); len(got) != 0 {
		t.Errorf("LineCommits = %v, want none", got)
	}
	if r.IsAncestor(option, head) || r.IsAncestor(head, option) {
		t.Error("an option is in a commit's history")
	}
	if got, err := r.CommitsBetween(option, head); err == nil {
		t.Errorf("CommitsBetween = %v, want an error", got)
	}
	if body, err := os.ReadFile(kept); err != nil || string(body) != "kept\n" {
		t.Errorf("the file holds %q (%v), want its contents kept", body, err)
	}
}

// A blame.ignoreRevsFile fails every blame in a repository without the file it
// names, and moves lines off the commits it lists where there is one, whether it
// is the user's setting or the repository's own.
func TestLineCommitsIgnoresTheIgnoredRevisions(t *testing.T) {
	for _, scope := range []string{"--global", "--local"} {
		t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
		t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
		dir, temp := t.TempDir(), t.TempDir()
		t.Setenv("TMPDIR", temp)
		for _, args := range [][]string{{"init", "--quiet"}, {"config", scope, "blame.ignoreRevsFile", ".git-blame-ignore-revs"}} {
			if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		commitFile(t, dir, "one\ntwo\n")
		fix := commitFile(t, dir, "one\nfixed\n")
		for _, listed := range []bool{false, true} {
			if listed {
				if err := os.WriteFile(filepath.Join(dir, ".git-blame-ignore-revs"), []byte(fix+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := (Repo{Dir: dir}).LineCommits(fix, "a.go", 2, 2); len(got) != 1 || !got[fix] {
				t.Errorf("%s, with the commit listed: %v: the fixed line was written by %v, want %s", scope, listed, got, fix)
			}
		}
		if left, err := os.ReadDir(temp); err != nil || len(left) != 0 {
			t.Errorf("%s: a blame leaves %v behind: %v", scope, left, err)
		}
	}
}

// A merge is one commit of the branch: what it brought in is not listed.
func TestCommitsBetweenListsAMergeAndNotWhatItBroughtIn(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	r := Repo{Dir: dir}
	run := func(args ...string) string {
		t.Helper()
		out, err := r.Git(append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(out)
	}
	run("init", "--quiet", "--initial-branch=main")
	start := commitFile(t, dir, "one\n")
	run("checkout", "--quiet", "-b", "source")
	commitFile(t, dir, "two\n")
	run("checkout", "--quiet", "main")
	run("merge", "--quiet", "--no-ff", "-m", "merge", "source")
	merge := run("rev-parse", "HEAD")

	got, err := r.CommitsBetween(start, merge)
	if err != nil || !slices.Equal(got, []string{merge}) {
		t.Errorf("CommitsBetween = %v (%v), want %v", got, err, []string{merge})
	}
}
