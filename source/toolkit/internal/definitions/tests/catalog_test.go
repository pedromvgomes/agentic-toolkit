package tests

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
)

// TestCatalogParses walks the real catalog tree at the repo root and
// asserts every entry-point file conforms to its category schema. Bundled
// resources (e.g. a skill's prompts/) are intentionally skipped via
// WalkCatalog, which only yields entry-point files.
func TestCatalogParses(t *testing.T) {
	root := repoRoot(t)
	defsDir := filepath.Join(root, definitions.DefinitionsDir)
	if _, err := os.Stat(defsDir); err != nil {
		t.Skipf("no catalog at %s: %v", defsDir, err)
	}

	fsys := os.DirFS(root)
	entries, err := definitions.WalkCatalog(fsys)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if len(entries) == 0 {
		t.Fatalf("no entry-point files discovered under %s", defsDir)
	}

	for _, e := range entries {
		t.Run(e.Path, func(t *testing.T) {
			def, err := definitions.ParseInCatalog(fsys, e.Path)
			if err != nil {
				t.Fatalf("parse failed: %v", err)
			}
			if def.GetCommon().Name == "" {
				t.Errorf("derived name is empty")
			}
		})
	}
}

// repoRoot finds the repo root by walking up from the test file's package
// directory looking for .git — a directory in a clone and a file in a worktree.
//
// go.mod is not the landmark: it lives under source/toolkit, so keying on it
// returns the module root and every catalog path resolves inside it.
func repoRoot(t *testing.T) string {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	dir := cwd
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no .git found walking up from %s", cwd)
		}
		dir = parent
	}
}
