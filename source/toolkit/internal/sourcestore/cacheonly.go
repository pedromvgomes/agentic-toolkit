package sourcestore

import (
	"errors"
	"fmt"
	"io/fs"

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

// Provide returns the cached worktree for the lockfile pin matching s.
// Errors with ErrPinNotFound if no pin matches, and with ErrSourceNotCached
// if the pinned commit is absent from the cache.
func (p *CacheOnlyProvider) Provide(s sourceref.Source) (fs.FS, resolver.ResolvedRef, error) {
	pin, ok := p.pins.lookup(s)
	if !ok {
		return nil, resolver.ResolvedRef{}, fmt.Errorf("%w: %s@%s; run `agtk sync` to pin it", ErrPinNotFound, s.URL, s.Ref)
	}
	repoURL, subPath := splitURL(s.URL)
	if !p.pins.cache.has(repoURL, pin.SHA) {
		return nil, resolver.ResolvedRef{}, fmt.Errorf("%w: %s@%s (%s); run `agtk sync` to fetch it", ErrSourceNotCached, pin.URL, pin.Ref, pin.SHA)
	}
	fsys, err := p.pins.cache.open(repoURL, pin.SHA, subPath)
	if err != nil {
		return nil, resolver.ResolvedRef{}, err
	}
	return fsys, resolver.ResolvedRef{Ref: pin.Ref, SHA: pin.SHA}, nil
}

// ErrSourceNotCached is returned by CacheOnlyProvider.Provide when a source
// is pinned but the cache holds no worktree for the pinned commit.
var ErrSourceNotCached = errors.New("pinned source not in the source cache")
