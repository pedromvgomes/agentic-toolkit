package tests

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitfixture"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

// trackedDir returns a repository whose index holds dir/staged.md and the link
// to-private, and whose work tree also holds private.md, which it does not.
func trackedDir(t *testing.T) string {
	t.Helper()
	gitfixture.New(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "dir"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dir/staged.md", "private.md"} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("private.md", filepath.Join(dir, "to-private")); err != nil {
		t.Skipf("this filesystem does not do symlinks: %v", err)
	}
	for _, args := range [][]string{{"init", "--quiet"}, {"add", "dir", "to-private"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return dir
}

func TestATrackedGuardReadsTrackedFilesAndListsEverything(t *testing.T) {
	tree, err := sourcestore.GuardTracked(trackedDir(t))
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := fs.ReadFile(tree, "dir/staged.md"); err != nil || string(raw) != "dir/staged.md" {
		t.Errorf("ReadFile = %q, %v", raw, err)
	}
	if entries, err := fs.ReadDir(tree, "."); err != nil || len(entries) != 4 {
		t.Errorf("ReadDir = %v, %v; want .git, dir, private.md and to-private", entries, err)
	}
	for _, name := range []string{".", "dir", "private.md"} {
		if _, err := fs.Stat(tree, name); err != nil {
			t.Errorf("Stat(%q) = %v", name, err)
		}
	}
	dir, err := tree.Open("dir")
	if err != nil {
		t.Fatalf("Open(dir) = %v", err)
	}
	_ = dir.Close()
}

func TestATrackedGuardRefusesAFileGitDoesNotTrack(t *testing.T) {
	tree, err := sourcestore.GuardTracked(trackedDir(t))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"private.md": "git does not track private.md; run `git add` on it",
		"to-private": "to-private leads to private.md, which git does not track; run `git add` on private.md",
	} {
		if _, err := fs.ReadFile(tree, name); err == nil || err.Error() != "readfile "+name+": "+want {
			t.Errorf("ReadFile(%q) = %v, want %q", name, err, want)
		}
		if f, err := tree.Open(name); err == nil || f != nil || err.Error() != "open "+name+": "+want {
			t.Errorf("Open(%q) = %v, %v; want %q", name, f, err, want)
		}
	}
}

func TestATrackedGuardOutsideARepositoryFails(t *testing.T) {
	gitfixture.New(t)
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))

	tree, err := sourcestore.GuardTracked(dir)
	if tree != nil || err == nil || !strings.HasPrefix(err.Error(), "cannot tell which files git tracks in "+dir+": git ") ||
		!strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("GuardTracked = %v, %v; want git's own refusal", tree, err)
	}
}
