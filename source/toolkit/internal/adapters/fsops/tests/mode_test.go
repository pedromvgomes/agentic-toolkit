package tests

import (
	"bytes"
	"errors"
	"fmt"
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

// manifestOf is the manifest of a render that wrote "f", executable or not.
func manifestOf(executable bool) fsops.ManifestState {
	m := fsops.NewManifestState()
	m.Files["f"] = "recorded"
	if executable {
		m.Executables["f"] = true
	}
	return m
}

func TestApplyWholeOp_RewritesOnAChangedRecordAndNeverOnTheModeOnDisk(t *testing.T) {
	cases := map[string]struct {
		existing string // "" means no file on disk
		disk     fs.FileMode
		old      fsops.ManifestState
		exec     bool
		verb     string
	}{
		"new script":                     {old: fsops.NewManifestState(), exec: true, verb: "wrote"},
		"new plain file":                 {old: fsops.NewManifestState(), verb: "wrote"},
		"bit added":                      {existing: "body", disk: 0o644, old: manifestOf(false), exec: true, verb: "wrote"},
		"bit removed":                    {existing: "body", disk: 0o755, old: manifestOf(true), verb: "wrote"},
		"script stripped on disk":        {existing: "body", disk: 0o600, old: manifestOf(true), exec: true, verb: "unchanged"},
		"plain file executable on disk":  {existing: "body", disk: 0o775, old: manifestOf(false), verb: "unchanged"},
		"changed content":                {existing: "old", disk: 0o600, old: manifestOf(false), verb: "wrote"},
		"untracked identical script":     {existing: "body", disk: 0o755, old: fsops.NewManifestState(), exec: true, verb: "wrote"},
		"untracked identical plain file": {existing: "body", disk: 0o755, old: fsops.NewManifestState(), verb: "unchanged"},
		"untracked different plain file": {existing: "old", disk: 0o644, old: fsops.NewManifestState(), verb: "wrote"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "f")
			if tc.existing != "" {
				if err := os.WriteFile(path, []byte(tc.existing), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, tc.disk); err != nil {
					t.Fatal(err)
				}
			}
			op := fsops.WholeOp{RelPath: "f", AbsPath: path, Content: []byte("body"), Executable: tc.exec}
			newManifest := fsops.NewManifestState()
			var out bytes.Buffer
			if err := fsops.New("test").ApplyWholeOp(op, tc.old, newManifest, &out); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			got := info.Mode().Perm()
			if tc.verb == "unchanged" {
				if got != tc.disk {
					t.Errorf("mode = %o, want %o left alone", got, tc.disk)
				}
			} else if (got&0o111 != 0) != tc.exec {
				// A replaced file is subject to the umask; its execute bit is not.
				t.Errorf("mode = %o, want executable %v", got, tc.exec)
			}
			if want := tc.verb + " " + path + "\n"; out.String() != want {
				t.Errorf("output = %q, want %q", out.String(), want)
			}
			if newManifest.Executables["f"] != tc.exec || len(newManifest.Executables) > 1 {
				t.Errorf("recorded %v, want executable %v", newManifest.Executables, tc.exec)
			}
		})
	}
}

// assertOnly fails when dir holds anything but the named entry.
func assertOnly(t *testing.T, dir, name string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != name {
		t.Errorf("%s holds %v, want only %s", dir, entries, name)
	}
}

func TestApplyWholeOp_AFailedReplaceLeavesNoTempFileAndKeepsTheRecord(t *testing.T) {
	for _, recorded := range []bool{true, false} {
		root := t.TempDir()
		// A name too long for the filesystem takes no rename.
		dest := filepath.Join(root, strings.Repeat("f", 300))
		op := fsops.WholeOp{RelPath: "f", AbsPath: dest, Content: []byte("body"), Executable: !recorded}
		newManifest := fsops.NewManifestState()
		var out bytes.Buffer
		err := fsops.New("test").ApplyWholeOp(op, manifestOf(recorded), newManifest, &out)
		if err == nil || !strings.HasPrefix(err.Error(), "test: write "+dest+": ") {
			t.Errorf("err = %v", err)
		}
		if out.String() != "" {
			t.Errorf("a failed write was reported: %q", out.String())
		}
		if newManifest.Executables["f"] != recorded {
			t.Errorf("recorded %v, want the record of the file on disk (%v)", newManifest.Executables, recorded)
		}
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
			t.Errorf("a failed write left %v behind, %v", entries, err)
		}
	}
}

func TestApplyWholeOp_ADirectoryThatTakesNoNewFileKeepsTheOldOne(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}
	root := t.TempDir()
	dest := filepath.Join(root, "f")
	if err := os.WriteFile(dest, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	op := fsops.WholeOp{RelPath: "f", AbsPath: dest, Content: []byte("body")}
	err := fsops.New("test").ApplyWholeOp(op, manifestOf(false), fsops.NewManifestState(), nil)
	if err == nil || !strings.HasPrefix(err.Error(), "test: write "+dest+": ") {
		t.Fatalf("err = %v, want a write failure", err)
	}
	if raw, err := os.ReadFile(dest); err != nil || string(raw) != "old" {
		t.Errorf("the old file reads %q, %v", raw, err)
	}
}

func TestDetectCollisions_AnUntrackedLinkIsACollision(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "f")
	if err := os.Symlink("nowhere", dest); err != nil {
		t.Fatal(err)
	}
	errs := fsops.New("test").DetectCollisions([]fsops.WholeOp{{RelPath: "f", AbsPath: dest}}, fsops.NewManifestState(), false)
	if len(errs) != 1 || errs[0].Error() != "test: "+dest+" exists and is not tracked by agtk; rerun with --force to overwrite" {
		t.Errorf("errs = %v", errs)
	}
}

func TestPreflight(t *testing.T) {
	const refused = "test: %s leads outside the project or into a .git directory; remove the symbolic link on that path, or the .git folder from the definition that has it"
	cases := map[string]struct {
		links    map[string]string // under the tmp directory, name to target
		followed string
		op       string
		key      string // a manifest key under the root p/.claude
		want     bool
	}{
		"nothing exists yet":             {followed: "p/a/b", want: true},
		"the project itself":             {followed: "p", want: true},
		"a link staying inside":          {links: map[string]string{"p/a": "other"}, followed: "p/a/f", want: true},
		"a dangling link staying inside": {links: map[string]string{"p/a": "gone"}, followed: "p/a", want: true},
		"an absolute link inside":        {links: map[string]string{"p/a": "%s/p/other"}, followed: "p/a/f", want: true},
		"a project that is a link":       {links: map[string]string{"alias": "p"}, followed: "alias/other/f", want: true},
		"a link out":                     {links: map[string]string{"p/a": "../out"}, followed: "p/a/f"},
		"a dangling link out":            {links: map[string]string{"p/a": "../gone"}, followed: "p/a"},
		"an absolute link out":           {links: map[string]string{"p/a": "%s/out"}, followed: "p/a/f"},
		"a link climbing from a link":    {links: map[string]string{"p/a": "other", "p/b": "a/../../out"}, followed: "p/b"},
		"a link into .git":               {links: map[string]string{"p/a": ".git/hooks"}, followed: "p/a/f"},
		"a .git in another case":         {followed: "p/.GIT/f"},
		"links that never end":           {links: map[string]string{"p/a": "a"}, followed: "p/a"},
		"a followed name that is a link": {links: map[string]string{"p/f": "../out/f"}, followed: "p/f"},
		"an op name that is a link":      {links: map[string]string{"p/f": "../out/f"}, op: "p/f", want: true},
		"an op in a linked directory":    {links: map[string]string{"p/a": "../out"}, op: "p/a/f"},
		"an op named .git":               {op: "p/a/.git"},
		"a key that is a link":           {links: map[string]string{"p/.claude/f": "../../out/f"}, key: "f", want: true},
		"a key in a linked directory":    {links: map[string]string{"p/.claude/a": "../../out"}, key: "a/f"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tmp, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{"p/other", "p/.git/hooks", "p/.claude", "out"} {
				if err := os.MkdirAll(filepath.Join(tmp, dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for at, target := range tc.links {
				if err := os.Symlink(strings.Replace(target, "%s", tmp, 1), filepath.Join(tmp, at)); err != nil {
					t.Fatal(err)
				}
			}
			project := "p"
			if _, ok := tc.links["alias"]; ok {
				project = "alias"
			}
			paths := fsops.Paths{Project: filepath.Join(tmp, project), Root: filepath.Join(tmp, "p", ".claude"), Manifest: fsops.NewManifestState()}
			var named string
			switch {
			case tc.followed != "":
				named = filepath.Join(tmp, tc.followed)
				paths.Followed = []string{named}
			case tc.op != "":
				named = filepath.Join(tmp, tc.op)
				paths.Ops = []fsops.WholeOp{{AbsPath: named}}
			default:
				named = filepath.Join(paths.Root, tc.key)
				paths.Manifest.Files[tc.key] = "h"
			}
			err = fsops.New("test").Preflight(paths)
			want := fmt.Sprintf(refused, named)
			if tc.want && err != nil {
				t.Errorf("err = %v, want none", err)
			} else if !tc.want && (err == nil || err.Error() != want) {
				t.Errorf("err = %v, want %q", err, want)
			}
		})
	}
}

// The bound on a chain of links is exact: one more link than it is refused.
func TestPreflightResolvesAChainOfFortyLinks(t *testing.T) {
	tmp := t.TempDir()
	for i := 1; i <= 41; i++ {
		if err := os.Symlink(fmt.Sprintf("l%d", i-1), filepath.Join(tmp, fmt.Sprintf("l%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name string) error {
		return fsops.New("test").Preflight(fsops.Paths{Project: tmp, Followed: []string{filepath.Join(tmp, name)}})
	}
	if err := check("l40"); err != nil {
		t.Errorf("40 links: %v", err)
	}
	if err := check("l41"); err == nil {
		t.Error("41 links were followed")
	}
}

func TestPreflightNamesEveryEntryThatLeavesTheRootAndEachPathOnce(t *testing.T) {
	project := t.TempDir()
	root := filepath.Join(project, ".claude")
	m := fsops.NewManifestState()
	m.Files["../x"], m.Files["."], m.Files[".git/config"], m.Files["out/f"] = "h", "h", "h", "h"
	op := fsops.WholeOp{AbsPath: filepath.Join(root, ".git", "config")}
	linked := fsops.WholeOp{AbsPath: filepath.Join(root, "out", "f")}
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "out")); err != nil {
		t.Fatal(err)
	}

	err := fsops.New("test").Preflight(fsops.Paths{Project: project, Root: root, Ops: []fsops.WholeOp{linked, op, {AbsPath: filepath.Join(root, "z")}}, Manifest: m})

	sidecar := filepath.Join(root, fsops.ManifestFileName)
	want := fmt.Sprintf("test: %s: entry %q leaves %s or names a .git directory; delete the entry\n", sidecar, ".", root) +
		fmt.Sprintf("test: %s: entry %q leaves %s or names a .git directory; delete the entry\n", sidecar, "../x", root) +
		fmt.Sprintf("test: %s: entry %q leaves %s or names a .git directory; delete the entry\n", sidecar, ".git/config", root) +
		fmt.Sprintf("test: %s leads outside the project or into a .git directory; remove the symbolic link on that path, or the .git folder from the definition that has it\n", op.AbsPath) +
		fmt.Sprintf("test: %s leads outside the project or into a .git directory; remove the symbolic link on that path, or the .git folder from the definition that has it", linked.AbsPath)
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

func TestRemoveStale_RefusesAKeyThatLeavesTheRootAndRetainsTheRecordOfOneItCannotRemove(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "full", "kept"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := fsops.NewManifestState()
	old.Files["a/.."], old.Files["full"] = "h1", "h2"
	old.Executables["full"] = true
	newManifest := fsops.NewManifestState()

	errs := fsops.New("test").RemoveStale(root, nil, old, newManifest, nil)
	if len(errs) != 2 {
		t.Fatalf("errs = %v", errs)
	}
	if _, err := os.Stat(root); err != nil {
		t.Errorf("the root was removed: %v", err)
	}
	if newManifest.Files["full"] != "h2" || !newManifest.Executables["full"] || len(newManifest.Files) != 1 {
		t.Errorf("new manifest = %+v", newManifest)
	}
}

func TestManifestListsExecutablesSorted(t *testing.T) {
	root := t.TempDir()
	m := fsops.NewManifestState()
	m.Executables["b"], m.Executables["a"] = true, true
	if err := fsops.New("test").WriteManifest(root, m); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, fsops.ManifestFileName))
	if err != nil {
		t.Fatal(err)
	}
	if want := "{\n  \"version\": 1,\n  \"files\": {},\n  \"executables\": [\n    \"a\",\n    \"b\"\n  ]\n}\n"; string(raw) != want {
		t.Errorf("manifest = %q", raw)
	}
	back, err := fsops.New("test").ReadManifest(root)
	if err != nil || !back.Executables["a"] || !back.Executables["b"] || len(back.Executables) != 2 {
		t.Errorf("read back %v, %v", back.Executables, err)
	}
	if err := os.WriteFile(filepath.Join(root, fsops.ManifestFileName), []byte(`{"executables": {}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := fsops.New("test").ReadManifest(root); err == nil {
		t.Error("an executables field that is not a list was accepted")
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

func TestApplyWholeOp_NamesADirectoryItCannotMake(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "a", "f")
	op := fsops.WholeOp{RelPath: "a/f", AbsPath: dest, Content: []byte("body")}
	oldManifest, newManifest := fsops.NewManifestState(), fsops.NewManifestState()
	oldManifest.Files["a/f"], oldManifest.Executables["a/f"] = "h", true
	err := fsops.New("test").ApplyWholeOp(op, oldManifest, newManifest, nil)
	if !newManifest.Executables["a/f"] {
		t.Error("the record of the executable file still on disk is lost")
	}
	if err == nil || !strings.HasPrefix(err.Error(), "test: mkdir "+filepath.Dir(dest)+": ") {
		t.Errorf("err = %v", err)
	}
}
