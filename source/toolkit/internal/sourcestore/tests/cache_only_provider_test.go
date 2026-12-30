package tests

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

// The pin names a repository a fetch would reach, so only the provider's
// refusal to fetch keeps the cache empty.
func TestCacheOnlyProvider_ColdCacheErrorsWithoutFetching(t *testing.T) {
	url, sha := fixtureRepo(t, map[string]string{"README.md": "x"})
	cacheRoot := t.TempDir()
	lock := &lockfile.Lockfile{
		Version: lockfile.Version,
		Sources: []lockfile.ResolvedSource{{URL: url, Ref: "main", SHA: sha}},
	}
	provider := sourcestore.NewCacheOnlyProvider(sourcestore.NewCache(cacheRoot), lock)

	_, _, err := provider.Provide(sourceref.Source{URL: url, Ref: "main"})
	if !errors.Is(err, sourcestore.ErrSourceNotCached) {
		t.Fatalf("expected ErrSourceNotCached, got %v", err)
	}
	for _, want := range []string{url, "main", sha, "agtk sync"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	entries, err := os.ReadDir(cacheRoot)
	if err != nil {
		t.Fatalf("read cache root: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("cache root gained %d entries; a cache-only provider must not fetch", len(entries))
	}
	if sourcestore.NewCache(cacheRoot).HasSource(url, sha) {
		t.Error("the pinned commit reached the cache")
	}
}

// The remote is moved away before Provide, so a warm-cache read that tried
// the network would fail.
func TestCacheOnlyProvider_ServesAWarmCacheWithTheRemoteGone(t *testing.T) {
	url, sha := fixtureRepo(t, map[string]string{
		"skills/foo/SKILL.md": "the foo skill",
	})
	directURL := url + "/skills/foo"
	cache := sourcestore.NewCache(t.TempDir())
	lock := &lockfile.Lockfile{
		Version: lockfile.Version,
		Sources: []lockfile.ResolvedSource{{URL: directURL, Ref: "main", SHA: sha}},
	}
	if err := sourcestore.NewFrozenProvider(cache, lock).Hydrate(); err != nil {
		t.Fatalf("Hydrate: %v", err)
	}
	bare := strings.TrimPrefix(url, "file://")
	moved := bare + ".gone"
	if err := os.Rename(bare, moved); err != nil {
		t.Fatalf("rename: %v", err)
	}
	defer func() { _ = os.Rename(moved, bare) }()

	provider := sourcestore.NewCacheOnlyProvider(cache, lock)
	fsys, rr, err := provider.Provide(sourceref.Source{URL: directURL})
	if err != nil {
		t.Fatalf("Provide: %v", err)
	}
	if rr.SHA != sha || rr.Ref != "main" {
		t.Errorf("rr = %+v, want sha=%s ref=main", rr, sha)
	}
	if got := readFSFile(t, fsys, "SKILL.md"); got != "the foo skill" {
		t.Errorf("SKILL.md content: %q", got)
	}
}

func TestCacheOnlyProvider_UnpinnedSourceErrorsNamingIt(t *testing.T) {
	url, sha := fixtureRepo(t, map[string]string{"README.md": "x"})
	lock := &lockfile.Lockfile{
		Version: lockfile.Version,
		Sources: []lockfile.ResolvedSource{{URL: url, Ref: "main", SHA: sha}},
	}
	provider := sourcestore.NewCacheOnlyProvider(sourcestore.NewCache(t.TempDir()), lock)

	_, _, err := provider.Provide(sourceref.Source{URL: "github.com/other/repo", Ref: "v1"})
	if !errors.Is(err, sourcestore.ErrPinNotFound) {
		t.Fatalf("expected ErrPinNotFound, got %v", err)
	}
	for _, want := range []string{"github.com/other/repo@v1", "agtk sync"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

const outsideSecret = "OUTSIDE THE WORKTREE"

// linkedFixture is fixtureRepo with a second commit adding links, each a
// symbolic link at its path to its target. It returns the bare repository's
// URL and the commit holding the links.
func linkedFixture(t *testing.T, files, links map[string]string) (url, sha string) {
	t.Helper()
	url, _ = fixtureRepo(t, files)
	bare := strings.TrimPrefix(url, "file://")
	work := t.TempDir()
	runGitOK(t, "", "clone", "--quiet", bare, work)
	for relPath, target := range links {
		full := filepath.Join(work, filepath.FromSlash(relPath))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
		}
		if err := os.Symlink(target, full); err != nil {
			t.Skipf("this filesystem does not do symlinks: %v", err)
		}
	}
	runGitOK(t, work, "-c", "user.email=t@t", "-c", "user.name=t", "add", "-A")
	runGitOK(t, work, "-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false",
		"commit", "--quiet", "-m", "links")
	runGitOK(t, work, "push", "--quiet", "origin", "main")
	return url, strings.TrimSpace(runGitOut(t, work, "rev-parse", "HEAD"))
}

// outsideDir is a directory outside every worktree holding secret.md.
func outsideDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secret.md"), []byte(outsideSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// cachedProvide hydrates the cache with url@sha and serves source through a
// cache-only provider.
func cachedProvide(t *testing.T, url, sha string, source sourceref.Source) fs.FS {
	t.Helper()
	cache := sourcestore.NewCache(t.TempDir())
	lock := &lockfile.Lockfile{
		Version: lockfile.Version,
		Sources: []lockfile.ResolvedSource{{URL: source.URL, Ref: "main", SHA: sha}},
	}
	if err := sourcestore.NewFrozenProvider(cache, lock).Hydrate(); err != nil {
		t.Fatalf("Hydrate: %v", err)
	}
	fsys, _, err := sourcestore.NewCacheOnlyProvider(cache, lock).Provide(source)
	if err != nil {
		t.Fatalf("Provide: %v", err)
	}
	return fsys
}

// assertRefused fails unless every read of name through fsys errors without
// returning the outside file's bytes.
func assertRefused(t *testing.T, fsys fs.FS, name string) {
	t.Helper()
	if b, err := fs.ReadFile(fsys, name); err == nil || strings.Contains(string(b), outsideSecret) {
		t.Errorf("ReadFile(%s) = %q, %v; want an error and none of the target's bytes", name, b, err)
	} else if strings.Contains(err.Error(), outsideSecret) {
		t.Errorf("ReadFile(%s) error carries the target's bytes: %v", name, err)
	}
	if f, err := fsys.Open(name); err == nil {
		f.Close()
		t.Errorf("Open(%s) succeeded through a symbolic link", name)
	}
	if _, err := fs.Stat(fsys, name); err == nil {
		t.Errorf("Stat(%s) succeeded through a symbolic link", name)
	}
}

func TestCacheOnlyProvider_RefusesANoteThatIsASymlinkOutOfTheWorktree(t *testing.T) {
	outside := outsideDir(t)
	url, sha := linkedFixture(t,
		map[string]string{"review-notes/ok.md": "the ok note"},
		map[string]string{"review-notes/leak.md": filepath.Join(outside, "secret.md")})
	fsys := cachedProvide(t, url, sha, sourceref.Source{URL: url, Ref: "main"})

	assertRefused(t, fsys, "review-notes/leak.md")
	if got := readFSFile(t, fsys, "review-notes/ok.md"); got != "the ok note" {
		t.Errorf("a regular note beside the link reads %q", got)
	}
	entries, err := fs.ReadDir(fsys, "review-notes")
	if err != nil {
		t.Fatalf("a directory holding a link does not list: %v", err)
	}
	if len(entries) != 2 {
		t.Errorf("review-notes lists %d entries, want the note and the link", len(entries))
	}
}

func TestCacheOnlyProvider_RefusesAReadThroughASymlinkedDirectory(t *testing.T) {
	outside := outsideDir(t)
	url, sha := linkedFixture(t,
		map[string]string{"review-notes/ok.md": "the ok note"},
		map[string]string{"review-notes/linked": outside})
	fsys := cachedProvide(t, url, sha, sourceref.Source{URL: url, Ref: "main"})

	assertRefused(t, fsys, "review-notes/linked/secret.md")
	if _, err := fs.ReadDir(fsys, "review-notes/linked"); err == nil {
		t.Error("ReadDir listed a directory through a symbolic link")
	}
	if got := readFSFile(t, fsys, "review-notes/ok.md"); got != "the ok note" {
		t.Errorf("a regular note beside the link reads %q", got)
	}
}

func TestCacheOnlyProvider_RefusesASourcePathThatIsASymlink(t *testing.T) {
	outside := outsideDir(t)
	url, sha := linkedFixture(t,
		map[string]string{"README.md": "x"},
		map[string]string{"stack": outside})
	fsys := cachedProvide(t, url, sha, sourceref.Source{URL: url + "/stack", Ref: "main"})

	assertRefused(t, fsys, "secret.md")
	if _, err := fs.ReadDir(fsys, "."); err == nil {
		t.Error("ReadDir listed a source path that is a symbolic link")
	}
}

// The guard serves a worktree root like any directory: the root itself, a
// regular file opened directly, and the usual refusals of a name io/fs forbids
// and of one the worktree lacks.
func TestCacheOnlyProvider_ServesTheWorktreeRootThroughTheGuard(t *testing.T) {
	url, sha := fixtureRepo(t, map[string]string{"review-notes/ok.md": "the ok note"})
	fsys := cachedProvide(t, url, sha, sourceref.Source{URL: url, Ref: "main"})

	info, err := fs.Stat(fsys, ".")
	if err != nil || !info.IsDir() {
		t.Fatalf("Stat(.) = %v, %v; want the worktree root as a directory", info, err)
	}
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		t.Fatalf("ReadDir(.): %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Contains(names, "review-notes") {
		t.Errorf("the worktree root lists %v, want review-notes among them", names)
	}

	f, err := fsys.Open("review-notes/ok.md")
	if err != nil {
		t.Fatalf("Open of a regular file: %v", err)
	}
	body, err := io.ReadAll(f)
	f.Close()
	if err != nil || string(body) != "the ok note" {
		t.Errorf("the opened note reads %q, %v", body, err)
	}

	for _, name := range []string{"../outside.md", "/review-notes/ok.md"} {
		if _, err := fsys.Open(name); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("Open(%q) = %v, want fs.ErrInvalid", name, err)
		}
	}
	if _, err := fs.ReadFile(fsys, "review-notes/missing.md"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadFile of a missing note = %v, want fs.ErrNotExist", err)
	}
}

// A pin whose in-repo path climbs out of the repository it names serves
// nothing: no read through it can start outside the cached worktree.
func TestCacheOnlyProvider_RefusesAnInRepoPathThatLeavesTheRepository(t *testing.T) {
	url, sha := fixtureRepo(t, map[string]string{"stacks/team.yaml": "skills: []\n"})
	cache := sourcestore.NewCache(t.TempDir())
	whole := &lockfile.Lockfile{
		Version: lockfile.Version,
		Sources: []lockfile.ResolvedSource{{URL: url, Ref: "main", SHA: sha}},
	}
	if err := sourcestore.NewFrozenProvider(cache, whole).Hydrate(); err != nil {
		t.Fatalf("Hydrate: %v", err)
	}
	climbing := url + "/stacks/../.."
	lock := &lockfile.Lockfile{
		Version: lockfile.Version,
		Sources: []lockfile.ResolvedSource{{URL: climbing, Ref: "main", SHA: sha}},
	}

	fsys, _, err := sourcestore.NewCacheOnlyProvider(cache, lock).Provide(sourceref.Source{URL: climbing, Ref: "main"})
	if err == nil {
		t.Fatalf("Provide served %v for a path leaving the repository", fsys)
	}
	if !strings.Contains(err.Error(), "stacks/../..") {
		t.Errorf("error %q does not name the in-repo path", err)
	}
}
