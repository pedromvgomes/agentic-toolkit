package tests

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/fsops"
)

// Compare sorts each path of the plan and the manifest into the buckets that
// say what a render would do to it, listing none twice.
func TestCompare(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("same", "v1")
	write("replanned", "v1")
	write("edited", "hand")
	write("stale", "v1")
	write("untracked", "v1")
	write("target", "v1")
	if err := os.Symlink("target", filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}

	manifest := fsops.NewManifestState()
	for _, name := range []string{"same", "replanned", "edited", "stale", "linked", "gone"} {
		manifest.Files[name] = fsops.ContentHash([]byte("v1"))
	}
	manifest.Ephemeral = []string{"kit"}
	op := func(name, content string) fsops.WholeOp {
		return fsops.SingleFileOp(root, "", name, []byte(content))
	}
	ops := []fsops.WholeOp{
		op("same", "v1"), op("replanned", "v2"), op("edited", "v1"), op("linked", "v1"),
		op("gone", "v2"), op("untracked", "v1"), op("absent", "v1"),
	}

	got := fsops.Compare(root, ops, manifest)
	want := fsops.Drift{
		Missing:   []string{"gone"},
		Modified:  []string{"edited", "linked", "replanned"},
		New:       []string{"absent", "untracked"},
		Stale:     []string{"stale"},
		Ephemeral: []string{"kit"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Compare = %+v, want %+v", got, want)
	}
}

// A drift is clean only when every bucket is empty.
func TestDriftClean(t *testing.T) {
	if !(fsops.Drift{}).Clean() {
		t.Error("the empty drift is not clean")
	}
	one := []string{"a"}
	for name, d := range map[string]fsops.Drift{
		"missing": {Missing: one}, "modified": {Modified: one}, "new": {New: one},
		"stale": {Stale: one}, "ephemeral": {Ephemeral: one},
	} {
		if d.Clean() {
			t.Errorf("a drift with %s is clean", name)
		}
	}
}
