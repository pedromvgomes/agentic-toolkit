package sourcestore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Cache is the on-disk source cache. Layout:
//
//	<root>/sources/<sha256(repoURL)>/<sha>/
//
// Worktrees are immutable per SHA. Two distinct repoURLs that map to the
// same SHA do not share storage — different paths under different URL
// digests. This is intentional: it preserves provenance and avoids
// having to canonicalize divergent URL spellings (https vs ssh, with or
// without `.git`).
type Cache struct {
	root string
	// ctx ends the git calls that fill the cache. A Cache lives for one
	// command, and resolver.SourceProvider, which reads through it, has no
	// context of its own to pass.
	ctx context.Context
}

// NewCache returns a Cache rooted at the given directory. The directory
// is created on demand by hydration calls; NewCache itself does not
// touch the filesystem.
func NewCache(root string) *Cache {
	return &Cache{root: root, ctx: context.Background()}
}

// Under returns the cache with every git call made through it ended once ctx
// is done.
func (c *Cache) Under(ctx context.Context) *Cache {
	return &Cache{root: c.root, ctx: ctx}
}

// DefaultCache returns a Cache rooted at $XDG_CACHE_HOME/agentic-toolkit
// (or ~/.cache/agentic-toolkit if XDG_CACHE_HOME is unset).
func DefaultCache() (*Cache, error) {
	base := os.Getenv("XDG_CACHE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("locate home for default cache: %w", err)
		}
		base = filepath.Join(home, ".cache")
	}
	return NewCache(filepath.Join(base, "agentic-toolkit")), nil
}

// Root returns the cache root directory.
func (c *Cache) Root() string { return c.root }

// shaDir returns the on-disk path for a (repoURL, sha) worktree.
func (c *Cache) shaDir(repoURL, sha string) string {
	h := sha256.Sum256([]byte(repoURL))
	return filepath.Join(c.root, "sources", hex.EncodeToString(h[:]), sha)
}

// has reports whether a worktree for (repoURL, sha) already exists.
func (c *Cache) has(repoURL, sha string) bool {
	return isDir(c.shaDir(repoURL, sha))
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// HasSource reports whether the cache already holds a worktree for the
// given source URL + sha. URL parsing matches the rest of the package:
// the `.git/` boundary separates the repo from any in-repo path, and
// the cache layout is keyed on the repo half. Public surface for
// status-style checks that need to know whether an `agtk fetch` is
// pending without doing the fetch.
func (c *Cache) HasSource(url, sha string) bool {
	repoURL, _ := splitURL(url)
	return c.has(repoURL, sha)
}

// scratchDir creates an empty directory under <root>/scratch/ for a probe to
// work in. The caller removes it; nothing under scratch/ is ever read as a
// cached source.
func (c *Cache) scratchDir() (string, error) {
	parent := filepath.Join(c.root, "scratch")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", fmt.Errorf("mkdir %s: %w", parent, err)
	}
	dir, err := os.MkdirTemp(parent, "probe-*")
	if err != nil {
		return "", fmt.Errorf("mkdir scratch under %s: %w", parent, err)
	}
	return dir, nil
}

// open returns an fs.FS over the cached worktree for (repoURL, sha),
// optionally rooted at subPath inside that worktree. A worktree is a checkout
// of third-party content, so a read through it dereferences only a relative
// link that stays inside the worktree and ends at a regular file, refuses
// every other link, and opens nothing but a regular file or a directory. The
// guard sits at the worktree root, below fs.Sub, so the components of subPath
// are resolved on every read as well as those of the name read, and a link
// may reach anywhere in the worktree but never past it.
func (c *Cache) open(repoURL, sha, subPath string) (fs.FS, error) {
	dir := c.shaDir(repoURL, sha)
	root := GuardLinks(os.DirFS(dir))
	if subPath == "" {
		return root, nil
	}
	sub, err := fs.Sub(root, subPath)
	if err != nil {
		return nil, fmt.Errorf("subpath %q in cached worktree %s: %w", subPath, dir, err)
	}
	return sub, nil
}
