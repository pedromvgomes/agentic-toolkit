package tests

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/fsops"
)

// occupied returns an op writing a file at a name a directory holds, with the
// named files below that directory.
func occupied(t *testing.T, files ...string) fsops.WholeOp {
	t.Helper()
	dest := filepath.Join(t.TempDir(), "ref")
	if err := os.MkdirAll(filepath.Join(dest, "x", "y"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(dest, filepath.FromSlash(name)), []byte("held"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return fsops.WholeOp{RelPath: "skills/ref", AbsPath: dest, Content: []byte("new")}
}

func TestDetectCollisions_ADirectoryOfTrackedFilesOrOfNoneIsNone(t *testing.T) {
	manifest := fsops.NewManifestState()
	manifest.Files["skills/ref/a"], manifest.Files["skills/ref/x/y/b"] = "h", "h"
	for name, op := range map[string]fsops.WholeOp{
		"empty":   occupied(t),
		"tracked": occupied(t, "a", "x/y/b"),
	} {
		for _, force := range []bool{false, true} {
			if errs := fsops.New("test").DetectCollisions([]fsops.WholeOp{op}, manifest, force); len(errs) != 0 {
				t.Errorf("%s force=%v: errs = %v", name, force, errs)
			}
		}
	}
}

func TestDetectCollisions_ADirectoryHoldingAnUntrackedFileOrLinkIsRefused(t *testing.T) {
	linked := occupied(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(linked.AbsPath, "x", "link")); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		op   fsops.WholeOp
		held string
	}{
		"file": {occupied(t, "x/mine"), "x/mine"},
		"link": {linked, "x/link"},
	} {
		manifest := fsops.NewManifestState()
		// A record of the name itself says nothing about what is below it.
		manifest.Files["skills/ref"] = "h"
		for _, force := range []bool{false, true} {
			errs := fsops.New("test").DetectCollisions([]fsops.WholeOp{tc.op}, manifest, force)
			want := "test: cannot replace directory " + tc.op.AbsPath + " with a file: it holds " +
				filepath.Join(tc.op.AbsPath, filepath.FromSlash(tc.held)) + ", which agtk did not write; move it elsewhere and render again"
			if len(errs) != 1 || errs[0].Error() != want {
				t.Errorf("%s force=%v: errs = %v, want %q", name, force, errs, want)
			}
		}
	}
}

func TestDetectCollisions_ForceTakesAnUntrackedFile(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(dest, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	errs := fsops.New("test").DetectCollisions([]fsops.WholeOp{{RelPath: "f", AbsPath: dest}}, fsops.NewManifestState(), true)
	if len(errs) != 0 {
		t.Errorf("errs = %v", errs)
	}
}

func TestApplyWholeOp_ReplacesADirectoryTreeThatHoldsNoFile(t *testing.T) {
	op := occupied(t)
	m := fsops.NewManifestState()
	if err := fsops.New("test").ApplyWholeOp(op, m, fsops.NewManifestState(), nil); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(op.AbsPath); err != nil || string(got) != "new" {
		t.Errorf("file = %q, %v", got, err)
	}
}

func TestApplyWholeOp_RemovesNoFileFromADirectoryInItsWay(t *testing.T) {
	op := occupied(t, "x/mine")
	err := fsops.New("test").ApplyWholeOp(op, fsops.NewManifestState(), fsops.NewManifestState(), nil)
	want := "test: clear directory " + op.AbsPath + ": remove " + op.AbsPath + ": directory not empty"
	if err == nil || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
	if got, rerr := os.ReadFile(filepath.Join(op.AbsPath, "x", "mine")); rerr != nil || string(got) != "held" {
		t.Errorf("the file below = %q, %v", got, rerr)
	}
}

// A tracked file that cannot be removed stays recorded, whatever the render
// then writes beside it.
func TestRemoveStale_AnUnremovedPathStaysRecordedThroughTheWrites(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "full", "kept"), 0o755); err != nil {
		t.Fatal(err)
	}
	old, next := fsops.NewManifestState(), fsops.NewManifestState()
	old.Files["full"] = "h1"
	ops := []fsops.WholeOp{{RelPath: "new", AbsPath: filepath.Join(root, "new"), Content: []byte("n")}}
	o := fsops.New("test")

	if errs := o.RemoveStale(root, ops, old, next, nil); len(errs) != 1 {
		t.Fatalf("errs = %v", errs)
	}
	if err := o.ApplyWholeOp(ops[0], old, next, nil); err != nil {
		t.Fatal(err)
	}
	if next.Files["full"] != "h1" || next.Files["new"] != fsops.ContentHash([]byte("n")) || len(next.Files) != 2 {
		t.Errorf("files = %v", next.Files)
	}
}
