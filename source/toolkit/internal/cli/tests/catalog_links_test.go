package tests

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// The catalog ships no symbolic links. A consumer renders a link only when it
// is a relative bundle companion naming a regular file inside the worktree,
// and a reader of the catalog on disk cannot tell such a link from one the
// render refuses, so every file is committed as itself.
func TestTheCatalogHoldsNoSymbolicLinks(t *testing.T) {
	catalog := filepath.Join(repoRoot(t), ".agentic-toolkit", "catalog")
	err := filepath.WalkDir(catalog, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			rel, _ := filepath.Rel(catalog, p)
			t.Errorf("catalog/%s is a symbolic link: commit the file it names instead", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The findings format is shared by two skills, each shipping its own copy;
// the copies stay byte-identical so both present findings the same way.
func TestTheSharedFindingsFormatIsIdenticalInEverySkillThatShipsIt(t *testing.T) {
	skills := filepath.Join(repoRoot(t), ".agentic-toolkit", "catalog", "skills")
	canonical := filepath.Join(skills, "panel-code-review", "references", "findings.md")
	want, err := os.ReadFile(canonical)
	if err != nil {
		t.Fatal(err)
	}
	for _, skill := range []string{"pr-review-resolver"} {
		got, err := os.ReadFile(filepath.Join(skills, skill, "references", "findings.md"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("skills/%s/references/findings.md differs from skills/panel-code-review/references/findings.md", skill)
		}
	}
}
