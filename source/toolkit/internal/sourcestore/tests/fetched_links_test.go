package tests

import (
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

// fetchedProviders are the providers that hydrate a source into the cache
// and serve it from there, each over its own cache.
func fetchedProviders(url, sha string) map[string]func(*sourcestore.Cache) resolver.SourceProvider {
	lock := &lockfile.Lockfile{
		Version: lockfile.Version,
		Sources: []lockfile.ResolvedSource{{URL: url, Ref: "main", SHA: sha}},
	}
	return map[string]func(*sourcestore.Cache) resolver.SourceProvider{
		"live":       func(c *sourcestore.Cache) resolver.SourceProvider { return sourcestore.NewLiveProvider(c) },
		"frozen":     func(c *sourcestore.Cache) resolver.SourceProvider { return sourcestore.NewFrozenProvider(c, lock) },
		"lock-first": func(c *sourcestore.Cache) resolver.SourceProvider { return sourcestore.NewLockFirstProvider(c, lock) },
	}
}

// A fetched worktree is third-party content: no provider that serves one
// reads through a link committed in it, while a regular file beside the link
// reads as committed.
func TestFetchedSourcesRefuseCommittedSymlinks(t *testing.T) {
	outside := outsideDir(t)
	url, sha := linkedFixture(t,
		map[string]string{"skills/foo/SKILL.md": "skill foo"},
		map[string]string{
			"skills/foo/notes.txt": filepath.Join(outside, "secret.md"),
			"skills/linked":        outside,
		})

	for name, build := range fetchedProviders(url, sha) {
		t.Run(name, func(t *testing.T) {
			fsys, _, err := build(sourcestore.NewCache(t.TempDir())).Provide(sourceref.Source{URL: url, Ref: "main"})
			if err != nil {
				t.Fatalf("Provide: %v", err)
			}
			assertRefused(t, fsys, "skills/foo/notes.txt")
			assertRefused(t, fsys, "skills/linked/secret.md")
			if _, err := fs.ReadDir(fsys, "skills/linked"); err == nil {
				t.Error("ReadDir listed a directory through a symbolic link")
			}
			if got := readFSFile(t, fsys, "skills/foo/SKILL.md"); got != "skill foo" {
				t.Errorf("a regular file beside the link reads %q", got)
			}
		})
	}
}

// A source URL whose in-repo path is itself a link serves nothing through it.
func TestFetchedSourceRefusesAnInRepoPathThatIsASymlink(t *testing.T) {
	outside := outsideDir(t)
	url, _ := linkedFixture(t,
		map[string]string{"README.md": "x"},
		map[string]string{"stack": outside})
	source := sourceref.Source{URL: url + "/stack", Ref: "main"}

	fsys, _, err := sourcestore.NewLiveProvider(sourcestore.NewCache(t.TempDir())).Provide(source)
	if err != nil {
		t.Fatalf("Provide: %v", err)
	}
	assertRefused(t, fsys, "secret.md")
	if _, err := fs.ReadDir(fsys, "."); err == nil {
		t.Error("ReadDir listed a source path that is a symbolic link")
	}
}

// Lstat and ReadLink answer for a link that is the last component without
// following it, and refuse a name reached through a linked directory.
func TestFetchedSourceDescribesALinkWithoutFollowingIt(t *testing.T) {
	outside := outsideDir(t)
	target := filepath.Join(outside, "secret.md")
	url, _ := linkedFixture(t,
		map[string]string{"skills/foo/SKILL.md": "skill foo"},
		map[string]string{
			"skills/foo/notes.txt": target,
			"skills/linked":        outside,
		})
	fsys, _, err := sourcestore.NewLiveProvider(sourcestore.NewCache(t.TempDir())).Provide(sourceref.Source{URL: url, Ref: "main"})
	if err != nil {
		t.Fatalf("Provide: %v", err)
	}

	info, err := fs.Lstat(fsys, "skills/foo/notes.txt")
	if err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("Lstat(notes.txt) = %v, %v; want the link itself", info, err)
	}
	if got, err := fs.ReadLink(fsys, "skills/foo/notes.txt"); err != nil || got != target {
		t.Errorf("ReadLink(notes.txt) = %q, %v; want %q", got, err, target)
	}
	if info, err := fs.Lstat(fsys, "skills/foo/SKILL.md"); err != nil || !info.Mode().IsRegular() {
		t.Errorf("Lstat(SKILL.md) = %v, %v; want a regular file", info, err)
	}
	if _, err := fs.Lstat(fsys, "skills/linked/secret.md"); err == nil {
		t.Error("Lstat answered for a name reached through a linked directory")
	}
	if _, err := fs.ReadLink(fsys, "skills/linked/secret.md"); err == nil {
		t.Error("ReadLink answered for a name reached through a linked directory")
	}
	if _, err := fs.Lstat(fsys, "../outside"); err == nil {
		t.Error("Lstat answered for a name io/fs forbids")
	}
	assertRefused(t, fsys, "skills/foo/notes.txt")
}
