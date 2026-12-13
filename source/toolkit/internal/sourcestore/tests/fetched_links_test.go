package tests

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/linkfs"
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

// escapingTarget is a relative link target that, followed on disk from any
// directory, reaches file: enough `..` to climb to the filesystem root, then
// file's absolute path.
func escapingTarget(file string) string {
	return strings.Repeat("../", 64) + strings.TrimPrefix(filepath.ToSlash(file), "/")
}

// A fetched worktree is third-party content: no provider that serves one
// reads through a link whose target is absolute or leaves the worktree, while
// a regular file beside the link reads as committed.
func TestFetchedSourcesRefuseALinkOutOfTheWorktree(t *testing.T) {
	outside := outsideDir(t)
	url, sha := linkedFixture(t,
		map[string]string{"skills/foo/SKILL.md": "skill foo"},
		map[string]string{
			"skills/foo/notes.txt":  filepath.Join(outside, "secret.md"),
			"skills/foo/escape.txt": escapingTarget(filepath.Join(outside, "secret.md")),
			"skills/linked":         outside,
		})

	for name, build := range fetchedProviders(url, sha) {
		t.Run(name, func(t *testing.T) {
			fsys, _, err := build(sourcestore.NewCache(t.TempDir())).Provide(sourceref.Source{URL: url, Ref: "main"})
			if err != nil {
				t.Fatalf("Provide: %v", err)
			}
			assertRefused(t, fsys, "skills/foo/notes.txt")
			assertRefused(t, fsys, "skills/foo/escape.txt")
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

// A relative link that stays inside the worktree and ends at a regular file
// reads that file's bytes, the shape of a skill sharing a sibling skill's
// reference file. The link still lists as a link.
func TestFetchedSourcesDereferenceAnInTreeLinkToARegularFile(t *testing.T) {
	url, sha := linkedFixture(t,
		map[string]string{
			"skills/a/SKILL.md":               "skill a",
			"skills/a/references/findings.md": "the shared findings format",
		},
		map[string]string{"skills/b/references/findings.md": "../../a/references/findings.md"})

	for name, build := range fetchedProviders(url, sha) {
		t.Run(name, func(t *testing.T) {
			fsys, _, err := build(sourcestore.NewCache(t.TempDir())).Provide(sourceref.Source{URL: url, Ref: "main"})
			if err != nil {
				t.Fatalf("Provide: %v", err)
			}
			if got := readFSFile(t, fsys, "skills/b/references/findings.md"); got != "the shared findings format" {
				t.Errorf("the in-tree link reads %q", got)
			}
			info, err := fs.Stat(fsys, "skills/b/references/findings.md")
			if err != nil || !info.Mode().IsRegular() || info.Name() != "findings.md" {
				t.Errorf("Stat(link) = %v, %v; want the regular file it resolves to, under the link's name", info, err)
			}
			f, err := fsys.Open("skills/b/references/findings.md")
			if err != nil {
				t.Fatalf("Open(link): %v", err)
			}
			f.Close()
			entries, err := fs.ReadDir(fsys, "skills/b/references")
			if err != nil || len(entries) != 1 || entries[0].Type()&fs.ModeSymlink == 0 {
				t.Errorf("ReadDir(skills/b/references) = %v, %v; want the link listed as a link", entries, err)
			}
		})
	}
}

// A link that ends at a directory is refused wherever the directory is, and
// a chain longer than the bound or a cycle is refused.
func TestFetchedSourcesRefuseLinksToDirectoriesChainsAndCycles(t *testing.T) {
	outside := outsideDir(t)
	links := map[string]string{
		"skills/b/inside":  "../a/references",
		"skills/b/outside": outside,
		"cycle/one":        "two",
		"cycle/two":        "one",
	}
	for i := 0; i <= linkfs.MaxHops; i++ {
		links[fmt.Sprintf("chain/l%d", i)] = fmt.Sprintf("l%d", i+1)
	}
	links[fmt.Sprintf("chain/l%d", linkfs.MaxHops)] = "../skills/a/references/findings.md"
	url, sha := linkedFixture(t,
		map[string]string{"skills/a/references/findings.md": "shared"},
		links)

	for name, build := range fetchedProviders(url, sha) {
		t.Run(name, func(t *testing.T) {
			fsys, _, err := build(sourcestore.NewCache(t.TempDir())).Provide(sourceref.Source{URL: url, Ref: "main"})
			if err != nil {
				t.Fatalf("Provide: %v", err)
			}
			for _, refused := range []string{
				"skills/b/inside", "skills/b/outside", "skills/b/outside/secret.md",
				"cycle/one", "chain/l0",
			} {
				assertRefused(t, fsys, refused)
			}
			if _, err := fs.ReadDir(fsys, "skills/b/inside"); err == nil {
				t.Error("ReadDir listed a directory through an in-tree symbolic link")
			}
			if got := readFSFile(t, fsys, "chain/l1"); got != "shared" {
				t.Errorf("a chain within the bound reads %q", got)
			}
		})
	}
}

// A linked directory on the way to a name is resolved the same way as a
// linked last component: inside the worktree it reads, out of it it does not.
func TestFetchedSourcesResolveALinkedDirectoryOnTheWay(t *testing.T) {
	outside := outsideDir(t)
	url, sha := linkedFixture(t,
		map[string]string{"real/findings.md": "shared"},
		map[string]string{
			"skills/a/refs": "../../real",
			"skills/a/away": escapingTarget(outside),
		})

	for name, build := range fetchedProviders(url, sha) {
		t.Run(name, func(t *testing.T) {
			fsys, _, err := build(sourcestore.NewCache(t.TempDir())).Provide(sourceref.Source{URL: url, Ref: "main"})
			if err != nil {
				t.Fatalf("Provide: %v", err)
			}
			if got := readFSFile(t, fsys, "skills/a/refs/findings.md"); got != "shared" {
				t.Errorf("a name through an in-tree linked directory reads %q", got)
			}
			assertRefused(t, fsys, "skills/a/away/secret.md")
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

// The cache-only provider serves review notes, handed to reviewers as
// written, so it refuses even a link that stays inside the worktree.
func TestCacheOnlyProviderRefusesAnInTreeLink(t *testing.T) {
	url, sha := linkedFixture(t,
		map[string]string{"review-notes/ok.md": "the ok note"},
		map[string]string{"review-notes/alias.md": "ok.md"})
	fsys := cachedProvide(t, url, sha, sourceref.Source{URL: url, Ref: "main"})

	if b, err := fs.ReadFile(fsys, "review-notes/alias.md"); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("ReadFile(alias.md) = %q, %v; want a symbolic-link refusal", b, err)
	}
	if _, err := fs.Stat(fsys, "review-notes/alias.md"); err == nil {
		t.Error("Stat answered through an in-tree link")
	}
	if got := readFSFile(t, fsys, "review-notes/ok.md"); got != "the ok note" {
		t.Errorf("the note the link names reads %q", got)
	}
}

// A fetched worktree is a whole repository, .git included: a companion link
// into it is refused, though the file it names is a regular file inside the
// worktree.
func TestFetchedSourcesRefuseALinkIntoTheWorktreesGitDirectory(t *testing.T) {
	url, sha := linkedFixture(t,
		map[string]string{"skills/foo/SKILL.md": "skill foo"},
		map[string]string{"skills/foo/fetch.txt": "../../.git/FETCH_HEAD"})

	for name, build := range fetchedProviders(url, sha) {
		t.Run(name, func(t *testing.T) {
			fsys, _, err := build(sourcestore.NewCache(t.TempDir())).Provide(sourceref.Source{URL: url, Ref: "main"})
			if err != nil {
				t.Fatalf("Provide: %v", err)
			}
			assertRefused(t, fsys, "skills/foo/fetch.txt")
			if _, err := fs.ReadFile(fsys, "skills/foo/fetch.txt"); err == nil || !strings.Contains(err.Error(), ".git directory") {
				t.Errorf("ReadFile(fetch.txt) error %v does not say the link points into .git", err)
			}
			assertRefused(t, fsys, ".git/FETCH_HEAD")
			if got := readFSFile(t, fsys, "skills/foo/SKILL.md"); got != "skill foo" {
				t.Errorf("a regular file beside the link reads %q", got)
			}
		})
	}
}

// The cache-only provider refuses a direct read into the worktree's .git, or
// into any directory named .git, in any letter case.
func TestCacheOnlyProviderRefusesADirectReadIntoAGitDirectory(t *testing.T) {
	url, sha := linkedFixture(t,
		map[string]string{"review-notes/ok.md": "the ok note"},
		map[string]string{"review-notes/alias.md": "ok.md"})
	fsys := cachedProvide(t, url, sha, sourceref.Source{URL: url, Ref: "main"})

	for _, name := range []string{".git/config", ".GIT/config", "sub/.git/x"} {
		if b, err := fs.ReadFile(fsys, name); err == nil || !strings.Contains(err.Error(), ".git directory") {
			t.Errorf("ReadFile(%s) = %q, %v; want a .git refusal", name, b, err)
		}
		if _, err := fs.Stat(fsys, name); err == nil {
			t.Errorf("Stat(%s) answered inside a .git directory", name)
		}
		if _, err := fs.Lstat(fsys, name); err == nil {
			t.Errorf("Lstat(%s) answered inside a .git directory", name)
		}
	}
	if got := readFSFile(t, fsys, "review-notes/ok.md"); got != "the ok note" {
		t.Errorf("a regular note reads %q", got)
	}
}
