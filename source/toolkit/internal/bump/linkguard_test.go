package bump

import (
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
