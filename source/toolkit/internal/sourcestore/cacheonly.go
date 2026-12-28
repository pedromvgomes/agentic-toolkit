package sourcestore

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
)

// CacheOnlyProvider implements resolver.SourceProvider against a lockfile
// and the source cache alone. It matches a source to its pin exactly as
// FrozenProvider does, but never touches the network: a source with no pin,
// or a pin whose commit the cache does not hold, is an error naming the pin
// and telling the caller to run `agtk sync`. It serves callers that must
// read pinned content without being able to fetch it, such as a code review.
type CacheOnlyProvider struct {
	pins *FrozenProvider
}

var _ resolver.SourceProvider = (*CacheOnlyProvider)(nil)

// NewCacheOnlyProvider builds a provider over the given lockfile contents
// that reads only what cache already holds.
func NewCacheOnlyProvider(cache *Cache, lock *lockfile.Lockfile) *CacheOnlyProvider {
	return &CacheOnlyProvider{pins: NewFrozenProvider(cache, lock)}
}

// Provide returns the cached worktree for the lockfile pin matching s. No
// read through it follows a symbolic link, even one that stays inside the
// worktree, or opens anything but a regular file or a directory: what it
// serves is handed to reviewers as written, and a review note has no
// companion a link could stand in for.
// Errors with ErrPinNotFound if no pin matches, lockfile.ErrSeveralRefs when s
// names no ref and no pin can be chosen for it, and with ErrSourceNotCached
// if the pinned commit is absent from the cache.
func (p *CacheOnlyProvider) Provide(s sourceref.Source) (fs.FS, resolver.ResolvedRef, error) {
	pin, err := p.pins.lock.Lookup(s.URL, s.Ref)
	if errors.Is(err, ErrPinNotFound) {
		return nil, resolver.ResolvedRef{}, fmt.Errorf("%w: %s@%s; run `agtk sync` to pin it", err, s.URL, s.Ref)
	}
	if err != nil {
		return nil, resolver.ResolvedRef{}, fmt.Errorf("%w: %s@%s", err, s.URL, s.Ref)
	}
	repoURL, subPath := splitURL(s.URL)
	if !p.pins.cache.has(repoURL, pin.SHA) {
		return nil, resolver.ResolvedRef{}, fmt.Errorf("%w: %s@%s (%s); run `agtk sync` to fetch it", ErrSourceNotCached, pin.URL, pin.Ref, pin.SHA)
	}
	fsys, err := p.openGuarded(repoURL, pin.SHA, subPath)
	if err != nil {
		return nil, resolver.ResolvedRef{}, err
	}
	return fsys, resolver.ResolvedRef{Ref: pin.Ref, SHA: pin.SHA}, nil
}

// openGuarded returns the cached worktree for (repoURL, sha) behind a guard
// that refuses every symbolic link, rooted at subPath when one is given. The guard
// sits at the worktree root, below fs.Sub, so the components of subPath are
// checked on every read as well as those of the name read.
func (p *CacheOnlyProvider) openGuarded(repoURL, sha, subPath string) (fs.FS, error) {
	dir := p.pins.cache.shaDir(repoURL, sha)
	root := refuseLinks(os.DirFS(dir))
	if subPath == "" {
		return root, nil
	}
	sub, err := fs.Sub(root, subPath)
	if err != nil {
		return nil, fmt.Errorf("subpath %q in cached worktree %s: %w", subPath, dir, err)
	}
	return sub, nil
}

// ErrSourceNotCached is returned by CacheOnlyProvider.Provide when a source
// is pinned but the cache holds no worktree for the pinned commit.
var ErrSourceNotCached = errors.New("pinned source not in the source cache")
