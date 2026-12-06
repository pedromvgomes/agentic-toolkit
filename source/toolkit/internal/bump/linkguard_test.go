package bump

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinkGuardRefusesADirectoryAboveTheDefinitionThatIsALink(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(outside, "foo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "foo", "SKILL.md"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	tree := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tree, "definitions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(tree, "definitions", "skills")); err != nil {
		t.Fatal(err)
	}
	g := guardLinks(os.DirFS(tree))

	sub, err := fs.Sub(g, "definitions/skills/foo")
	if err != nil {
		t.Fatal(err)
	}
	for name, read := range map[string]func() error{
		"open":    func() error { _, err := sub.Open("SKILL.md"); return err },
		"hash":    func() error { _, err := hashTree(sub, ".", nil); return err },
		"readdir": func() error { _, err := fs.ReadDir(g, "definitions/skills"); return err },
		"lstat":   func() error { _, err := fs.Lstat(g, "definitions/skills/foo"); return err },
	} {
		err := read()
		if err == nil {
			t.Errorf("%s read through a linked directory above the definition", name)
			continue
		}
		if strings.Contains(err.Error(), outside) {
			t.Errorf("%s: the error names a path outside the tree: %v", name, err)
		}
	}
}

func TestLinkGuardStillReportsALinkInsideATreeAsALink(t *testing.T) {
	tree := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tree, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../elsewhere", filepath.Join(tree, "d", "l")); err != nil {
		t.Fatal(err)
	}
	g := guardLinks(os.DirFS(tree))
	if target, err := fs.ReadLink(g, "d/l"); err != nil || target != "../elsewhere" {
		t.Errorf("ReadLink = %q, %v; want the link's own target", target, err)
	}
	if _, err := g.Open("d/l"); err == nil {
		t.Error("Open followed a link")
	}
}

func TestLinkGuardOfNothingIsNothing(t *testing.T) {
	if g := guardLinks(nil); g != nil {
		t.Errorf("guardLinks(nil) = %v, want nil", g)
	}
}

func TestLinkGuardRefusesEveryReadThroughALinkedDirectory(t *testing.T) {
	tree := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tree, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "real", "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(tree, "link")); err != nil {
		t.Fatal(err)
	}
	g := guardLinks(os.DirFS(tree)).(linkGuard)

	for name, read := range map[string]func() error{
		"open":     func() error { _, err := g.Open("link/f.txt"); return err },
		"readfile": func() error { _, err := g.ReadFile("link/f.txt"); return err },
		"readdir":  func() error { _, err := g.ReadDir("link"); return err },
		"stat":     func() error { _, err := g.Stat("link/f.txt"); return err },
		"lstat":    func() error { _, err := g.Lstat("link/f.txt"); return err },
		"readlink": func() error {
			target, err := g.ReadLink("link/f.txt")
			if target != "" {
				t.Errorf("readlink through a linked directory returned %q", target)
			}
			return err
		},
	} {
		if err := read(); err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("%s through a linked directory: error = %v, want the link named", name, err)
		}
	}
}

func TestLinkGuardRefusesAnInvalidPathAndAnAbsentComponent(t *testing.T) {
	tree := t.TempDir()
	if err := os.WriteFile(filepath.Join(tree, "f.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := guardLinks(os.DirFS(tree)).(linkGuard)

	if _, err := g.ReadFile("../f.txt"); !errors.Is(err, fs.ErrInvalid) {
		t.Errorf("a path leaving the tree: error = %v, want ErrInvalid", err)
	}
	if _, err := g.ReadFile("absent/f.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a path through an absent directory: error = %v, want ErrNotExist", err)
	}
	if data, err := g.ReadFile("f.txt"); err != nil || string(data) != "x" {
		t.Errorf("ReadFile of a plain file = %q, %v", data, err)
	}
	if entries, err := g.ReadDir("."); err != nil || len(entries) != 1 {
		t.Errorf("ReadDir of the root = %v, %v", entries, err)
	}
	if info, err := g.Stat("f.txt"); err != nil || info.Size() != 1 {
		t.Errorf("Stat of a plain file = %v, %v", info, err)
	}
}
