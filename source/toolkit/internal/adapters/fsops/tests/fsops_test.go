package tests

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/fsops"
	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// sourceFS is typed as the fs.FS interface, not a concrete fstest.MapFS,
// so that passing nil for the "no SourceFS" test case produces a true nil
// interface rather than a non-nil interface wrapping a nil map.
func planned(name, entryPath string, sourceFS fs.FS) resolver.PlannedDefinition {
	return resolver.PlannedDefinition{
		Category:   definitions.CategorySkill,
		Name:       name,
		EntryPath:  entryPath,
		SourceFS:   sourceFS,
		Definition: &definitions.Skill{Common: definitions.Common{Name: name, Description: "d"}},
	}
}

func renderEntry(def definitions.Definition) ([]byte, error) {
	return []byte("---\nname: " + def.GetCommon().Name + "\n---\nbody\n"), nil
}

func TestBuildBundleOps_CopiesCompanionsAndSkipsEntry(t *testing.T) {
	src := fstest.MapFS{
		"skills/foo/SKILL.md":       &fstest.MapFile{Data: []byte("ignored: rendered from Definition instead")},
		"skills/foo/scripts/run.sh": &fstest.MapFile{Data: []byte("#!/bin/sh\necho hi\n")},
	}
	d := planned("foo", "skills/foo/SKILL.md", src)

	ops, err := fsops.New("test").BuildBundleOps(d, "/root", "skills", "SKILL.md", renderEntry)
	if err != nil {
		t.Fatalf("BuildBundleOps: %v", err)
	}
	if len(ops) != 2 {
		t.Fatalf("want 2 ops (entry + companion), got %d: %+v", len(ops), ops)
	}

	var entry, companion *fsops.WholeOp
	for i := range ops {
		switch ops[i].RelPath {
		case "skills/foo/SKILL.md":
			entry = &ops[i]
		case "skills/foo/scripts/run.sh":
			companion = &ops[i]
		}
	}
	if entry == nil || !strings.Contains(string(entry.Content), "name: foo") {
		t.Fatalf("entry op missing or not rendered from Definition: %+v", entry)
	}
	if companion == nil || string(companion.Content) != "#!/bin/sh\necho hi\n" {
		t.Fatalf("companion op missing or not copied verbatim: %+v", companion)
	}
	if entry.AbsPath != filepath.Join("/root", "skills", "foo", "SKILL.md") {
		t.Errorf("entry AbsPath = %q", entry.AbsPath)
	}
}

func TestBuildBundleOps_NilSourceFSSkipsCompanionsSilently(t *testing.T) {
	d := planned("foo", "skills/foo/SKILL.md", nil)
	ops, err := fsops.New("test").BuildBundleOps(d, "/root", "skills", "SKILL.md", renderEntry)
	if err != nil {
		t.Fatalf("BuildBundleOps: %v", err)
	}
	if len(ops) != 1 {
		t.Fatalf("want just the entry op, got %d", len(ops))
	}
}

func TestSingleFileOp(t *testing.T) {
	op := fsops.SingleFileOp("/root", "rules", "foo.md", []byte("content"))
	if op.RelPath != "rules/foo.md" {
		t.Errorf("RelPath = %q", op.RelPath)
	}
	if op.AbsPath != filepath.Join("/root", "rules", "foo.md") {
		t.Errorf("AbsPath = %q", op.AbsPath)
	}
}

func TestDetectCollisions(t *testing.T) {
	tmp := t.TempDir()
	untracked := filepath.Join(tmp, "untracked.md")
	if err := os.WriteFile(untracked, []byte("hand-written"), 0o644); err != nil {
		t.Fatal(err)
	}
	tracked := filepath.Join(tmp, "tracked.md")
	if err := os.WriteFile(tracked, []byte("agtk-owned"), 0o644); err != nil {
		t.Fatal(err)
	}
	ops := []fsops.WholeOp{
		{RelPath: "untracked.md", AbsPath: untracked},
		{RelPath: "tracked.md", AbsPath: tracked},
		{RelPath: "new.md", AbsPath: filepath.Join(tmp, "new.md")},
	}
	manifest := fsops.NewManifestState()
	manifest.Files["tracked.md"] = "somehash"

	errs := fsops.New("test").DetectCollisions(ops, manifest)
	if len(errs) != 1 {
		t.Fatalf("want exactly 1 collision, got %d: %v", len(errs), errs)
	}
	if !strings.Contains(errs[0].Error(), untracked) {
		t.Errorf("collision error should name the untracked file, got %q", errs[0])
	}
}

func TestApplyWholeOp_WritesAndSkipsUnchanged(t *testing.T) {
	tmp := t.TempDir()
	op := fsops.WholeOp{
		RelPath: "sub/file.md",
		AbsPath: filepath.Join(tmp, "sub", "file.md"),
		Content: []byte("hello"),
	}
	ops := fsops.New("test")
	m := fsops.NewManifestState()

	var out bytes.Buffer
	if err := ops.ApplyWholeOp(op, m, m, &out); err != nil {
		t.Fatalf("ApplyWholeOp: %v", err)
	}
	if !strings.Contains(out.String(), "wrote ") {
		t.Errorf("expected a wrote line, got %q", out.String())
	}
	got, err := os.ReadFile(op.AbsPath)
	if err != nil || string(got) != "hello" {
		t.Fatalf("file not written correctly: %v %q", err, got)
	}
	if m.Files["sub/file.md"] != fsops.ContentHash([]byte("hello")) {
		t.Errorf("manifest not updated with content hash")
	}

	out.Reset()
	if err := ops.ApplyWholeOp(op, m, m, &out); err != nil {
		t.Fatalf("ApplyWholeOp (repeat): %v", err)
	}
	if !strings.Contains(out.String(), "unchanged ") {
		t.Errorf("expected an unchanged line on identical re-apply, got %q", out.String())
	}
}

func TestRemoveStale(t *testing.T) {
	tmp := t.TempDir()
	stale := filepath.Join(tmp, "stale.md")
	if err := os.WriteFile(stale, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(tmp, "kept.md")
	if err := os.WriteFile(kept, []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldManifest := fsops.NewManifestState()
	oldManifest.Files["stale.md"] = "h1"
	oldManifest.Files["kept.md"] = "h2"
	newManifest := fsops.NewManifestState()
	newManifest.Files["kept.md"] = "h2"

	var out bytes.Buffer
	errs := fsops.New("test").RemoveStale(tmp, oldManifest, newManifest, &out)
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale.md should have been removed")
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("kept.md should still exist: %v", err)
	}
	if !strings.Contains(out.String(), "removed") {
		t.Errorf("expected a removed line, got %q", out.String())
	}
}

// TestRemoveStale_RefusesEntriesOutsideRoot: the manifest is committed,
// so its keys are input to a render rather than something the render
// wrote. An entry that resolves outside the root is reported and the
// file it names is left alone — otherwise checking out a branch and
// rendering deletes whatever the entry points at.
func TestRemoveStale_RefusesEntriesOutsideRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outsider := filepath.Join(base, "outsider.md")
	if err := os.WriteFile(outsider, []byte("not agtk's"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldManifest := fsops.NewManifestState()
	oldManifest.Files["../outsider.md"] = "h1"
	oldManifest.Files[".."] = "h2"

	var out bytes.Buffer
	errs := fsops.New("test").RemoveStale(root, oldManifest, fsops.NewManifestState(), &out)
	if len(errs) != 2 {
		t.Fatalf("want one error per escaping entry, got %d: %v", len(errs), errs)
	}
	for _, err := range errs {
		if !strings.Contains(err.Error(), "resolves outside") {
			t.Errorf("error should say why it refused: %v", err)
		}
	}
	if _, err := os.Stat(outsider); err != nil {
		t.Errorf("a file outside the root was removed: %v", err)
	}
	if _, err := os.Stat(base); err != nil {
		t.Errorf("the root's parent was removed: %v", err)
	}
	if strings.Contains(out.String(), "removed") {
		t.Errorf("a refused entry was reported as removed: %q", out.String())
	}
}

// TestRemoveStale_KeepsTrackingAFileItCannotRemove: a stale file whose
// removal fails is still on disk, so it stays in the new manifest with
// its previous hash and the next render retries it. Dropped, it would be
// a file nothing tracks.
func TestRemoveStale_KeepsTrackingAFileItCannotRemove(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes do not refuse removal on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}
	root := t.TempDir()
	locked := filepath.Join(root, "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(locked, "stale.md")
	if err := os.WriteFile(stale, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	oldManifest := fsops.NewManifestState()
	oldManifest.Files["locked/stale.md"] = "h1"
	newManifest := fsops.NewManifestState()

	var out bytes.Buffer
	errs := fsops.New("test").RemoveStale(root, oldManifest, newManifest, &out)
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "remove stale") {
		t.Fatalf("want one removal failure, got %v", errs)
	}
	if newManifest.Files["locked/stale.md"] != "h1" {
		t.Errorf("the unremoved file left the manifest: %v", newManifest.Files)
	}
	if strings.Contains(out.String(), "removed") {
		t.Errorf("a failed removal was reported as removed: %q", out.String())
	}
}

// TestRemoveStale_DropsEntriesWhoseDirectoryBecameAFile: a regular file
// where a tracked directory was cannot hold the tracked path, so the
// entry is dropped rather than failing every later render.
func TestRemoveStale_DropsEntriesWhoseDirectoryBecameAFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "extra"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldManifest := fsops.NewManifestState()
	oldManifest.Files["extra/SKILL.md"] = "h1"
	oldManifest.Files["extra/sub/SKILL.md"] = "h2"
	newManifest := fsops.NewManifestState()

	errs := fsops.New("test").RemoveStale(root, oldManifest, newManifest, nil)
	if len(errs) != 0 {
		t.Fatalf("want no errors, got %v", errs)
	}
	if len(newManifest.Files) != 0 {
		t.Errorf("entries under a file stayed tracked: %v", newManifest.Files)
	}
}

// TestRemoveStale_RefusesEntriesBehindAnEscapingSymlink: `..` segments
// are one way out of the root and a symlinked ancestor is the other. A
// lexical check passes the second, and the removal then follows the
// link out of the repository — so containment is decided after
// resolving symlinks.
func TestRemoveStale_RefusesEntriesBehindAnEscapingSymlink(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{root, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	victim := filepath.Join(outside, "victim.md")
	if err := os.WriteFile(victim, []byte("not agtk's"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	oldManifest := fsops.NewManifestState()
	oldManifest.Files["escape/victim.md"] = "h1"

	errs := fsops.New("test").RemoveStale(root, oldManifest, fsops.NewManifestState(), nil)
	if len(errs) != 1 {
		t.Fatalf("want one refusal, got %d: %v", len(errs), errs)
	}
	if !strings.Contains(errs[0].Error(), "resolves outside") {
		t.Errorf("error should say why it refused: %v", errs[0])
	}
	if _, err := os.Stat(victim); err != nil {
		t.Errorf("a file outside the root was deleted through a symlink: %v", err)
	}
}

// TestRemoveStale_FollowsSymlinksThatStayInside: the check refuses an
// escape, not a symlink. A consumer whose layout routes a directory
// through one still gets its stale files cleaned up.
func TestRemoveStale_FollowsSymlinksThatStayInside(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(real, "stale.md")
	if err := os.WriteFile(stale, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(root, "via")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	oldManifest := fsops.NewManifestState()
	oldManifest.Files["via/stale.md"] = "h1"

	errs := fsops.New("test").RemoveStale(root, oldManifest, fsops.NewManifestState(), nil)
	if len(errs) != 0 {
		t.Fatalf("a symlink staying inside the root was refused: %v", errs)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale file behind an internal symlink was not removed: %v", err)
	}
}

func TestManifestRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	ops := fsops.New("test")

	empty, err := ops.ReadManifest(tmp)
	if err != nil {
		t.Fatalf("ReadManifest (missing): %v", err)
	}
	if len(empty.Files) != 0 {
		t.Errorf("missing manifest should read as empty, got %+v", empty)
	}

	m := fsops.NewManifestState()
	m.Files["a.md"] = "hash-a"
	if err := ops.WriteManifest(tmp, m); err != nil {
		t.Fatalf("WriteManifest: %v", err)
	}

	got, err := ops.ReadManifest(tmp)
	if err != nil {
		t.Fatalf("ReadManifest: %v", err)
	}
	if got.Files["a.md"] != "hash-a" {
		t.Errorf("round-tripped manifest = %+v", got)
	}
	if _, err := os.Stat(filepath.Join(tmp, fsops.ManifestFileName)); err != nil {
		t.Errorf("manifest file not written at expected name: %v", err)
	}
}

func TestReportDryRunWholeOps(t *testing.T) {
	tmp := t.TempDir()
	existing := filepath.Join(tmp, "existing.md")
	if err := os.WriteFile(existing, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	ops := []fsops.WholeOp{
		{RelPath: "existing.md", AbsPath: existing, Content: []byte("new")},
		{RelPath: "brand-new.md", AbsPath: filepath.Join(tmp, "brand-new.md"), Content: []byte("x")},
	}
	manifest := fsops.NewManifestState()
	manifest.Files["existing.md"] = "irrelevant"
	manifest.Files["gone.md"] = "irrelevant"

	var out bytes.Buffer
	fsops.New("test").ReportDryRunWholeOps(&out, ops, tmp, manifest)
	got := out.String()

	for _, want := range []string{"would update", "would write", "would remove"} {
		if !strings.Contains(got, want) {
			t.Errorf("dry-run report missing %q, got:\n%s", want, got)
		}
	}
	if _, err := os.ReadFile(existing); err != nil {
		t.Fatalf("dry-run must not touch the filesystem: %v", err)
	}
}

func TestBuildActionOps_RefusesSymbolicLinksInTheSource(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "real", "a.md"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(src, "linkdir")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(src, "real", "linkfile")); err != nil {
		t.Fatal(err)
	}
	for _, from := range []string{"linkdir", "linkdir/secret", "real"} {
		d := resolver.PlannedDefinition{
			Name:    "s",
			RepoFS:  os.DirFS(src),
			Actions: []stack.Action{{Copy: &stack.CopyAction{From: from, To: "x"}}},
		}
		if _, err := fsops.New("claude").BuildActionOps(d, t.TempDir(), "skills"); err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("copy from %q: want a symbolic-link refusal, got %v", from, err)
		}
	}
}

// TestRemoveStale_KeepsTrackingAnEntryWhoseDirectoryCannotBeResolved: a
// tracked path whose directory is a symlink loop may still hold the file,
// so the failure is reported and the entry keeps its previous hash.
func TestRemoveStale_KeepsTrackingAnEntryWhoseDirectoryCannotBeResolved(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink(filepath.Join(root, "loop"), filepath.Join(root, "loop")); err != nil {
		t.Fatalf("create a symlink loop: %v", err)
	}
	oldManifest := fsops.NewManifestState()
	oldManifest.Files["loop/SKILL.md"] = "h1"
	newManifest := fsops.NewManifestState()

	errs := fsops.New("test").RemoveStale(root, oldManifest, newManifest, nil)
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "resolve stale") {
		t.Fatalf("want one resolve failure, got %v", errs)
	}
	if newManifest.Files["loop/SKILL.md"] != "h1" {
		t.Errorf("the unresolved entry left the manifest: %v", newManifest.Files)
	}
}

// linkedCompanionBundle writes skills/foo/SKILL.md under a fresh repository
// directory and a companion link named linkName pointing at target, and
// returns the directory with foo planned the way the resolver plans a bundle:
// RepoFS at the repository root, SourceFS rooted at the bundle directory and
// SourceDir naming it. It skips the test when the filesystem cannot create
// symbolic links.
func linkedCompanionBundle(t *testing.T, linkName, target string) (string, resolver.PlannedDefinition) {
	t.Helper()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "skills", "foo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "skills", "foo", "SKILL.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(repo, "skills", "foo", filepath.FromSlash(linkName))
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("this filesystem does not do symlinks: %v", err)
	}
	repoFS := os.DirFS(repo)
	sub, err := fs.Sub(repoFS, "skills/foo")
	if err != nil {
		t.Fatal(err)
	}
	d := planned("foo", "SKILL.md", sub)
	d.RepoFS = repoFS
	d.SourceDir = "skills/foo"
	return repo, d
}

// writeRepoFile writes body at rel under repo.
func writeRepoFile(t *testing.T, repo, rel, body string) {
	t.Helper()
	full := filepath.Join(repo, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// assertBundleRefusesLink requires d's render to fail naming the link, with
// no op returned and none carrying forbidden.
func assertBundleRefusesLink(t *testing.T, d resolver.PlannedDefinition, linkName, forbidden string) {
	t.Helper()
	ops, err := fsops.New("test").BuildBundleOps(d, t.TempDir(), "skills", "SKILL.md", renderEntry)
	if err == nil || !strings.Contains(err.Error(), "symbolic link "+linkName) {
		t.Fatalf("want a refusal naming symbolic link %s, got %v", linkName, err)
	}
	if len(ops) != 0 {
		t.Errorf("want no ops from a refused bundle, got %d", len(ops))
	}
	for _, op := range ops {
		if forbidden != "" && strings.Contains(string(op.Content), forbidden) {
			t.Errorf("the link's target reached op %s", op.RelPath)
		}
	}
}

func TestBuildBundleOps_RendersACompanionLinkToASiblingSkillsFile(t *testing.T) {
	repo, d := linkedCompanionBundle(t, "references/findings.md", "../../bar/references/findings.md")
	writeRepoFile(t, repo, "skills/bar/references/findings.md", "the shared findings format")

	ops, err := fsops.New("test").BuildBundleOps(d, t.TempDir(), "skills", "SKILL.md", renderEntry)
	if err != nil {
		t.Fatalf("BuildBundleOps: %v", err)
	}
	var found bool
	for _, op := range ops {
		if op.RelPath == "skills/foo/references/findings.md" {
			found = true
			if string(op.Content) != "the shared findings format" {
				t.Errorf("the linked companion renders %q", op.Content)
			}
		}
	}
	if !found {
		t.Errorf("no op for the linked companion: %v", ops)
	}
}

func TestBuildBundleOps_RendersACompanionLinkInABundleRootedAtTheRepository(t *testing.T) {
	repo, _ := linkedCompanionBundle(t, "notes.txt", filepath.Join("..", "..", "shared.txt"))
	writeRepoFile(t, repo, "shared.txt", "shared bytes")
	d := planned("foo", "skills/foo/SKILL.md", os.DirFS(repo))
	d.RepoFS = os.DirFS(repo)

	ops, err := fsops.New("test").BuildBundleOps(d, t.TempDir(), "skills", "SKILL.md", renderEntry)
	if err != nil {
		t.Fatalf("BuildBundleOps: %v", err)
	}
	if len(ops) != 2 || string(ops[1].Content) != "shared bytes" || ops[1].RelPath != "skills/foo/notes.txt" {
		t.Errorf("want the entry and notes.txt carrying the shared file, got %+v", ops)
	}
}

func TestBuildBundleOps_RefusesACompanionLinkWithAnAbsoluteTarget(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(secret, []byte("outside secret bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, d := linkedCompanionBundle(t, "notes.txt", secret)
	assertBundleRefusesLink(t, d, "notes.txt", "outside secret bytes")
}

func TestBuildBundleOps_RefusesACompanionLinkThatLeavesTheRepository(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(secret, []byte("outside secret bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	escape := strings.Repeat("../", 64) + strings.TrimPrefix(filepath.ToSlash(secret), "/")
	_, d := linkedCompanionBundle(t, "notes.txt", escape)
	assertBundleRefusesLink(t, d, "notes.txt", "outside secret bytes")
}

func TestBuildBundleOps_RefusesACompanionLinkToADirectory(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "inner.txt"), []byte("linked directory bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, d := linkedCompanionBundle(t, "refs", outside)
	assertBundleRefusesLink(t, d, "refs", "linked directory bytes")

	repo, d := linkedCompanionBundle(t, "refs", "../bar/references")
	writeRepoFile(t, repo, "skills/bar/references/findings.md", "in-tree directory bytes")
	assertBundleRefusesLink(t, d, "refs", "in-tree directory bytes")
}

func TestBuildBundleOps_RefusesADanglingCompanionLink(t *testing.T) {
	_, d := linkedCompanionBundle(t, "missing.txt", "does-not-exist")
	assertBundleRefusesLink(t, d, "missing.txt", "")
}

func TestBuildBundleOps_RefusesALocalBundleWhoseDirectoryIsALink(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "other", "SKILL.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "other", "reference.txt"), []byte("linked bundle bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tmp, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "other"), filepath.Join(tmp, "skills", "foo")); err != nil {
		t.Skipf("this filesystem does not do symlinks: %v", err)
	}
	sub, err := fs.Sub(os.DirFS(tmp), "skills/foo")
	if err != nil {
		t.Fatal(err)
	}
	d := planned("foo", "SKILL.md", sub)
	d.RepoFS = os.DirFS(tmp)
	ops, err := fsops.New("test").BuildBundleOps(d, t.TempDir(), "skills", "SKILL.md", renderEntry)
	if err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("want a symbolic-link refusal, got %v", err)
	}
	if len(ops) != 0 {
		t.Errorf("want no ops from a linked bundle directory, got %d", len(ops))
	}
}

// brokenFS serves a MapFS but fails Lstat of the names in failLstat and Open
// of the names in failOpen.
type brokenFS struct {
	fstest.MapFS
	failLstat map[string]bool
	failOpen  map[string]bool
}

func (b brokenFS) Lstat(name string) (fs.FileInfo, error) {
	if b.failLstat[name] {
		return nil, &fs.PathError{Op: "lstat", Path: name, Err: errors.New("lstat broke")}
	}
	return b.MapFS.Lstat(name)
}

func (b brokenFS) Open(name string) (fs.File, error) {
	if b.failOpen[name] {
		return nil, &fs.PathError{Op: "open", Path: name, Err: errors.New("open broke")}
	}
	return b.MapFS.Open(name)
}

func TestBuildBundleOps_RefusesABundleWhoseRootCannotBeStated(t *testing.T) {
	src := brokenFS{
		MapFS:     fstest.MapFS{"SKILL.md": &fstest.MapFile{Data: []byte("x")}},
		failLstat: map[string]bool{".": true},
	}
	ops, err := fsops.New("test").BuildBundleOps(planned("foo", "SKILL.md", src), t.TempDir(), "skills", "SKILL.md", renderEntry)
	if err == nil || !strings.Contains(err.Error(), "test: walk bundle skills/foo: lstat .: lstat broke") {
		t.Fatalf("want the lstat failure named, got %v", err)
	}
	if len(ops) != 0 {
		t.Errorf("want no ops, got %d", len(ops))
	}
}

func TestBuildBundleOps_RefusesACompanionLinkWhenTheBundleHasNoRepository(t *testing.T) {
	src := fstest.MapFS{
		"SKILL.md": &fstest.MapFile{Data: []byte("x")},
		"link":     &fstest.MapFile{Data: []byte("SKILL.md"), Mode: fs.ModeSymlink},
	}
	ops, err := fsops.New("test").BuildBundleOps(planned("foo", "SKILL.md", src), t.TempDir(), "skills", "SKILL.md", renderEntry)
	if err == nil || !strings.Contains(err.Error(), "link is a symbolic link and the bundle has no repository to resolve it in") {
		t.Fatalf("want the missing-repository refusal, got %v", err)
	}
	if len(ops) != 0 {
		t.Errorf("want no ops, got %d", len(ops))
	}
}

func TestBuildBundleOps_RefusesACompanionLinkWhoseTargetCannotBeRead(t *testing.T) {
	src := fstest.MapFS{
		"SKILL.md": &fstest.MapFile{Data: []byte("x")},
		"link":     &fstest.MapFile{Data: []byte("../shared.txt"), Mode: fs.ModeSymlink},
	}
	repo := brokenFS{
		MapFS: fstest.MapFS{
			"skills/foo/link":   &fstest.MapFile{Data: []byte("../shared.txt"), Mode: fs.ModeSymlink},
			"skills/shared.txt": &fstest.MapFile{Data: []byte("shared")},
		},
		failOpen: map[string]bool{"skills/shared.txt": true},
	}
	d := planned("foo", "SKILL.md", src)
	d.RepoFS = repo
	d.SourceDir = "skills/foo"
	ops, err := fsops.New("test").BuildBundleOps(d, t.TempDir(), "skills", "SKILL.md", renderEntry)
	if err == nil || !strings.Contains(err.Error(), "symbolic link link: open skills/shared.txt: open broke") {
		t.Fatalf("want the read failure named, got %v", err)
	}
	if len(ops) != 0 {
		t.Errorf("want no ops, got %d", len(ops))
	}
}

func (b brokenFS) ReadFile(name string) ([]byte, error) {
	if b.failOpen[name] {
		return nil, &fs.PathError{Op: "open", Path: name, Err: errors.New("open broke")}
	}
	return b.MapFS.ReadFile(name)
}
