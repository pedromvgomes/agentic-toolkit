package tests

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

func baseFS(t *testing.T, r *repo, base string) fs.FS {
	t.Helper()
	fsys, err := reviewrun.NewBaseFS(r.dir, base)
	if err != nil {
		t.Fatalf("open the base's tree: %v", err)
	}
	return fsys
}

func readBase(t *testing.T, fsys fs.FS, name string) string {
	t.Helper()
	body, err := fs.ReadFile(fsys, name)
	if err != nil {
		t.Fatalf("read %s from the base: %v", name, err)
	}
	return string(body)
}

// The view is a well-formed fs.FS holding the base's files at their
// repository-relative paths.
func TestTheBaseFSServesTheBasesTree(t *testing.T) {
	r := newRepo(t)
	r.write(".agentic-toolkit/manifest.yaml", "stacks: []\n")
	r.write(".agentic-toolkit/catalog/stacks/team.yaml", "review-notes:\n  - git\n")
	r.write(".agentic-toolkit/catalog/review-notes/git.md", "NOTE\n")
	r.write("main.go", "package main\n")
	base := r.commit("base")

	fsys := baseFS(t, r, base)

	if err := fstest.TestFS(fsys,
		".agentic-toolkit/manifest.yaml",
		".agentic-toolkit/catalog/stacks/team.yaml",
		".agentic-toolkit/catalog/review-notes/git.md",
		"main.go",
	); err != nil {
		t.Fatal(err)
	}
	if got := readBase(t, fsys, ".agentic-toolkit/catalog/review-notes/git.md"); got != "NOTE\n" {
		t.Errorf("the note reads %q", got)
	}
}

// What the branch or the working tree holds is not the base's, so the view
// shows the base's contents and none of the files added since.
func TestTheBaseFSIgnoresEverythingAfterTheBase(t *testing.T) {
	r := newRepo(t)
	r.write("rules.md", "BASE\n")
	base := r.commit("base")
	r.write("rules.md", "BRANCH\n")
	r.write("added.md", "COMMITTED LATER\n")
	r.commit("branch")
	r.write("rules.md", "WORKING TREE\n")
	r.write("untracked.md", "ONLY ON DISK\n")

	fsys := baseFS(t, r, base)

	if got := readBase(t, fsys, "rules.md"); got != "BASE\n" {
		t.Errorf("rules.md reads %q, want the base's", got)
	}
	for _, name := range []string{"added.md", "untracked.md"} {
		if _, err := fs.Stat(fsys, name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s, absent at the base, stats as %v", name, err)
		}
	}
}

// A symlink at the base resolves outside the tree, so the view holds no entry
// for it, and its presence is no reason to refuse the rest.
func TestTheBaseFSLeavesOutASymlink(t *testing.T) {
	r := newRepo(t)
	r.write("skills/foo/SKILL.md", "body\n")
	if err := os.Symlink("/etc/hosts", filepath.Join(r.dir, "skills/foo/hosts")); err != nil {
		t.Skipf("this filesystem does not do symlinks: %v", err)
	}
	base := r.commit("with a link")

	fsys := baseFS(t, r, base)

	if _, err := fs.ReadFile(fsys, "skills/foo/hosts"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the symlink reads as %v, want it absent", err)
	}
	entries, err := fs.ReadDir(fsys, "skills/foo")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "SKILL.md" {
		t.Errorf("skills/foo lists %v, want only SKILL.md", entries)
	}
}

// A directory's ReadDir(0) returns every entry not yet read and no error, as
// fs.ReadDirFile requires of any n <= 0.
func TestTheBaseFSReadDirOfZeroReturnsEveryRemainingEntry(t *testing.T) {
	r := newRepo(t)
	r.write("skills/a.md", "a\n")
	r.write("skills/b.md", "b\n")
	r.write("skills/c.md", "c\n")
	base := r.commit("three files")

	f, err := baseFS(t, r, base).Open("skills")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dir, ok := f.(fs.ReadDirFile)
	if !ok {
		t.Fatalf("skills opens as %T, want an fs.ReadDirFile", f)
	}
	if first, err := dir.ReadDir(1); err != nil || len(first) != 1 {
		t.Fatalf("ReadDir(1) = %v, %v, want one entry", first, err)
	}
	rest, err := dir.ReadDir(0)
	if err != nil {
		t.Fatalf("ReadDir(0): %v", err)
	}
	if len(rest) != 2 {
		t.Errorf("ReadDir(0) = %v, want the two entries left", rest)
	}
}

// Instruction files and the directories a CLI reads settings from are
// withheld here as they are from every review root, and a submodule is a
// second repository the view does not hold.
func TestTheBaseFSWithholdsWhatTheReviewRootWithholds(t *testing.T) {
	inner := newRepo(t)
	inner.write("lib.go", "package lib\n")
	inner.commit("inner")

	r := newRepo(t)
	r.write("CLAUDE.md", "instructions\n")
	r.write("docs/AGENTS.md", "instructions\n")
	r.write(".claude/settings.json", "{}\n")
	r.write(".codex/config.toml", "x = 1\n")
	r.write("main.go", "package main\n")
	r.commit("outer")
	r.git("-c", "protocol.file.allow=always", "submodule", "add", inner.dir, "vendor/dep")
	base := r.commit("with a submodule")

	fsys := baseFS(t, r, base)

	for _, name := range []string{"CLAUDE.md", "docs/AGENTS.md", ".claude/settings.json", ".codex/config.toml", "vendor/dep", "vendor/dep/lib.go"} {
		if _, err := fs.Stat(fsys, name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s stats as %v, want it withheld", name, err)
		}
	}
	for _, dir := range []string{"docs", ".claude", ".codex", "vendor"} {
		if _, err := fs.Stat(fsys, dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s, holding nothing served, stats as %v", dir, err)
		}
	}
}

// The view and the review root BuildRoot writes for one base hold the same
// files with the same contents.
func TestTheBaseFSHoldsWhatTheReviewRootWouldHold(t *testing.T) {
	r := newRepo(t)
	r.write("a.go", "package a\n")
	r.write("nested/deep/b.txt", "b\n")
	r.write("AGENTS.md", "instructions\n")
	r.write("bin/run.sh", "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(r.dir, "bin/run.sh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.go", filepath.Join(r.dir, "link.go")); err != nil {
		t.Skipf("this filesystem does not do symlinks: %v", err)
	}
	base := r.commit("base")

	root := buildRoot(t, r, base)
	onDisk := map[string]string{}
	err := filepath.WalkDir(root.Code, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(p) // #nosec G304 -- under the test's own review root
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root.Code, p)
		onDisk[filepath.ToSlash(rel)] = string(body)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	fsys := baseFS(t, r, base)
	served := map[string]string{}
	err = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		served[p] = readBase(t, fsys, p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(served, onDisk) {
		t.Errorf("the view holds %v, the review root %v", served, onDisk)
	}
	info, err := fs.Stat(fsys, "bin/run.sh")
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o100 == 0 {
		t.Errorf("bin/run.sh has mode %v, want it executable", info.Mode())
	}
}

func TestTheBaseFSRefusesABaseThatDoesNotResolve(t *testing.T) {
	r := newRepo(t)
	r.write("a.go", "package a\n")
	r.commit("base")

	for _, base := range []string{"no-such-ref", "--output=x", ""} {
		if _, err := reviewrun.NewBaseFS(r.dir, base); err == nil {
			t.Errorf("base %q opened", base)
		}
	}
	if _, err := os.Stat(filepath.Join(r.dir, "x")); !os.IsNotExist(err) {
		t.Errorf("a dashed base reached git as an option: %v", err)
	}
}

// Reading the base costs no write to the system temporary directory, which is
// what a dry run promises: with that directory unwritable, the view still
// opens and serves.
func TestTheBaseFSWritesNothingToTheTemporaryDirectory(t *testing.T) {
	r := newRepo(t)
	r.write("a.go", "package a\n")
	base := r.commit("base")

	tmp := t.TempDir()
	if err := os.Chmod(tmp, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(tmp, 0o700) })
	t.Setenv("TMPDIR", tmp)

	fsys := baseFS(t, r, base)
	if got := readBase(t, fsys, "a.go"); !strings.HasPrefix(got, "package a") {
		t.Errorf("a.go reads %q", got)
	}
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Errorf("the temporary directory gained %d entries", len(entries))
	}
}
