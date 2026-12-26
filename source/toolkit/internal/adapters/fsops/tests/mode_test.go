package tests

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/fsops"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

func executableByRelPath(ops []fsops.WholeOp) map[string]bool {
	out := map[string]bool{}
	for _, op := range ops {
		out[op.RelPath] = op.Executable
	}
	return out
}

func assertExecutable(t *testing.T, ops []fsops.WholeOp, want map[string]bool) {
	t.Helper()
	got := executableByRelPath(ops)
	if len(got) != len(want) {
		t.Fatalf("ops = %v, want %v", got, want)
	}
	for rel, exec := range want {
		if have, ok := got[rel]; !ok || have != exec {
			t.Errorf("%s: executable = %v (planned %v), want %v", rel, have, ok, exec)
		}
	}
}

func TestBuildBundleOps_RecordsWhichCompanionsAreExecutable(t *testing.T) {
	src := fstest.MapFS{
		"SKILL.md":      &fstest.MapFile{Data: []byte("x"), Mode: 0o755},
		"run.sh":        &fstest.MapFile{Data: []byte("x"), Mode: 0o755},
		"group-only.sh": &fstest.MapFile{Data: []byte("x"), Mode: 0o654},
		"notes.md":      &fstest.MapFile{Data: []byte("x"), Mode: 0o644},
	}
	ops, err := fsops.New("test").BuildBundleOps(planned("foo", "SKILL.md", src), t.TempDir(), "skills", "SKILL.md", renderEntry)
	if err != nil {
		t.Fatal(err)
	}
	assertExecutable(t, ops, map[string]bool{
		"skills/foo/SKILL.md":      false,
		"skills/foo/run.sh":        true,
		"skills/foo/group-only.sh": true,
		"skills/foo/notes.md":      false,
	})
}

func TestBuildBundleOps_TakesALinkedCompanionsModeFromTheFileItNames(t *testing.T) {
	repo, d := linkedCompanionBundle(t, "run.sh", "../bar/run.sh")
	writeRepoFile(t, repo, "skills/bar/run.sh", "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(repo, "skills/bar/run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	ops, err := fsops.New("test").BuildBundleOps(d, t.TempDir(), "skills", "SKILL.md", renderEntry)
	if err != nil {
		t.Fatal(err)
	}
	assertExecutable(t, ops, map[string]bool{"skills/foo/SKILL.md": false, "skills/foo/run.sh": true})
}

func TestBuildActionOps_RecordsWhichCopiedFilesAreExecutable(t *testing.T) {
	repo := fstest.MapFS{
		"tool.sh":      &fstest.MapFile{Data: []byte("x"), Mode: 0o755},
		"dir/run.sh":   &fstest.MapFile{Data: []byte("x"), Mode: 0o755},
		"dir/notes.md": &fstest.MapFile{Data: []byte("x"), Mode: 0o644},
	}
	d := planned("foo", "SKILL.md", nil)
	d.RepoFS = repo
	d.Actions = []stack.Action{
		{Copy: &stack.CopyAction{From: "tool.sh", To: "tool.sh"}},
		{Copy: &stack.CopyAction{From: "dir", To: "dir"}},
	}
	ops, err := fsops.New("test").BuildActionOps(d, t.TempDir(), "skills")
	if err != nil {
		t.Fatal(err)
	}
	assertExecutable(t, ops, map[string]bool{
		"skills/foo/tool.sh":      true,
		"skills/foo/dir/run.sh":   true,
		"skills/foo/dir/notes.md": false,
	})
}

func TestApplyWholeOp_AddsOnlyAMissingExecuteBit(t *testing.T) {
	cases := map[string]struct {
		existing string // "" means no file on disk
		before   fs.FileMode
		exec     bool
		after    fs.FileMode
		verb     string
	}{
		"new script":                            {"", 0, true, 0o755, "wrote"},
		"new plain file":                        {"", 0, false, 0o644, "wrote"},
		"unchanged script missing the bit":      {"body", 0o644, true, 0o755, "wrote"},
		"unchanged plain file carrying the bit": {"body", 0o755, false, 0o755, "unchanged"},
		"changed script missing the bit":        {"old", 0o644, true, 0o755, "wrote"},
		"changed plain file carrying the bit":   {"old", 0o755, false, 0o755, "wrote"},
		"private script missing the bit":        {"body", 0o600, true, 0o700, "wrote"},
		"shared script missing the bit":         {"body", 0o664, true, 0o775, "wrote"},
		"private script":                        {"body", 0o700, true, 0o700, "unchanged"},
		"private plain file":                    {"body", 0o600, false, 0o600, "unchanged"},
		"group-writable plain file":             {"body", 0o664, false, 0o664, "unchanged"},
		"changed private plain file":            {"old", 0o600, false, 0o600, "wrote"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "f")
			if tc.existing != "" {
				if err := os.WriteFile(path, []byte(tc.existing), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, tc.before); err != nil {
					t.Fatal(err)
				}
			}
			op := fsops.WholeOp{RelPath: "f", AbsPath: path, Content: []byte("body"), Executable: tc.exec}
			var out bytes.Buffer
			if err := fsops.New("test").ApplyWholeOp(op, fsops.NewManifestState(), &out); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			got := info.Mode().Perm()
			if tc.existing == "" {
				// A new file is subject to the umask; its execute bit is not.
				if (got&0o111 != 0) != tc.exec {
					t.Errorf("mode = %o, want executable %v", got, tc.exec)
				}
			} else if got != tc.after {
				t.Errorf("mode = %o, want %o", got, tc.after)
			}
			if want := tc.verb + " " + path + "\n"; out.String() != want {
				t.Errorf("output = %q, want %q", out.String(), want)
			}
		})
	}
}

func TestReportDryRunWholeOps_NamesAMissingExecuteBit(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "run.sh")
	if err := os.WriteFile(script, []byte("body"), 0o600); err != nil {
		t.Fatal(err)
	}
	op := fsops.WholeOp{RelPath: "run.sh", AbsPath: script, Content: []byte("body"), Executable: true}
	var out bytes.Buffer
	fsops.New("test").ReportDryRunWholeOps(&out, []fsops.WholeOp{op}, root, fsops.NewManifestState())
	if want := "would update " + script + "\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
	info, err := os.Stat(script)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("a dry run changed the mode to %o", info.Mode().Perm())
	}
}

// noInfoFS serves a MapFS whose directory entries cannot be described.
type noInfoFS struct{ fstest.MapFS }

func (f noInfoFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := f.MapFS.ReadDir(name)
	for i := range entries {
		entries[i] = noInfoEntry{entries[i]}
	}
	return entries, err
}

type noInfoEntry struct{ fs.DirEntry }

func (noInfoEntry) Info() (fs.FileInfo, error) { return nil, errors.New("info broke") }

// A file whose mode cannot be read fails the render: written without one, a
// script would render as a plain file.
func TestAFileThatCannotBeDescribedFailsTheBuild(t *testing.T) {
	src := noInfoFS{fstest.MapFS{"dir/run.sh": &fstest.MapFile{Data: []byte("x")}}}
	d := planned("foo", "SKILL.md", src)
	d.RepoFS = src
	d.Actions = []stack.Action{{Copy: &stack.CopyAction{From: "dir", To: "dir"}}}

	_, err := fsops.New("test").BuildBundleOps(d, t.TempDir(), "skills", "SKILL.md", renderEntry)
	if err == nil || err.Error() != "test: walk bundle skills/foo: info broke" {
		t.Errorf("bundle err = %v", err)
	}
	_, err = fsops.New("test").BuildActionOps(d, t.TempDir(), "skills")
	if err == nil || err.Error() != `test: skills/foo: copy "dir": info broke` {
		t.Errorf("action err = %v", err)
	}
}

func TestApplyWholeOp_NamesAWriteThatFails(t *testing.T) {
	dir := t.TempDir()
	op := fsops.WholeOp{RelPath: "f", AbsPath: dir, Content: []byte("body")}
	var out bytes.Buffer
	err := fsops.New("test").ApplyWholeOp(op, fsops.NewManifestState(), &out)
	if err == nil || !strings.HasPrefix(err.Error(), "test: write "+dir+": ") {
		t.Errorf("err = %v", err)
	}
	if out.String() != "" {
		t.Errorf("a failed write was reported: %q", out.String())
	}
}
