package sourcestore

import (
	"errors"
	"fmt"
	"io/fs"
	"sync"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
)

// LiveProvider implements resolver.SourceProvider against a live remote.
// The first Provide of a (repository, ref) pair resolves the ref to a SHA via
// `git ls-remote`; every later Provide of the same pair reuses that answer for
// the provider's lifetime, then hydrates the cache for the SHA if absent. It
// is the provider used by `agtk lock`, where the goal is to write a fresh
// lockfile.
//
// One provider gives one ref one commit. A ref reached twice in one walk (two
// sub-paths of one repository, or a stack extended from two places) would
// otherwise resolve twice, and a branch that moves between the two calls
// would put one (URL, Ref) in the plan at two commits.
type LiveProvider struct {
	cache *Cache

	mu       sync.Mutex
	resolved map[srcKey]resolver.ResolvedRef
	// commits holds the commit of each ref by the name the remote gives it.
	commits map[srcKey]string
}

// NewLiveProvider returns a provider that resolves refs against the
// network and writes into cache.
func NewLiveProvider(cache *Cache) *LiveProvider {
	return &LiveProvider{cache: cache, resolved: map[srcKey]resolver.ResolvedRef{}, commits: map[srcKey]string{}}
}

// Provide resolves s and returns an fs.FS rooted appropriately for the
// URL shape (whole-source vs direct-ref). The returned ResolvedRef
// always carries a non-empty Ref — empty input refs are filled in with
// the remote's default branch name.
func (p *LiveProvider) Provide(s sourceref.Source) (fs.FS, resolver.ResolvedRef, error) {
	repoURL, subPath := splitURL(s.URL)
	sha, resolvedRef, err := p.resolve(repoURL, s.Ref)
	if err != nil {
		return nil, resolver.ResolvedRef{}, err
	}
	if !p.cache.has(repoURL, sha) {
		if err := gitFetch(p.cache.ctx, repoURL, resolvedRef, sha, p.cache.shaDir(repoURL, sha)); err != nil {
			return nil, resolver.ResolvedRef{}, err
		}
	}
	fsys, err := p.cache.open(repoURL, sha, subPath)
	if err != nil {
		return nil, resolver.ResolvedRef{}, err
	}
	return fsys, resolver.ResolvedRef{Ref: resolvedRef, SHA: sha}, nil
}

// resolve returns the commit ref names on repoURL, asking the remote only the
// first time the pair is seen. Two refs that name one ref of the remote, as an
// empty ref and the default branch do, stand at the commit the first of them
// got, even when the branch moves in between. A failed resolution is not
// remembered, so a later call asks again.
func (p *LiveProvider) resolve(repoURL, ref string) (sha, resolvedRef string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	asked := srcKey{URL: repoURL, Ref: ref}
	if rr, ok := p.resolved[asked]; ok {
		return rr.SHA, rr.Ref, nil
	}
	sha, resolvedRef, fullName, err := gitResolveRef(p.cache.ctx, repoURL, ref)
	if err != nil {
		return "", "", fmt.Errorf("ls-remote %s: %w", repoURL, err)
	}
	named := srcKey{URL: repoURL, Ref: fullName}
	if first, ok := p.commits[named]; ok {
		sha = first
	}
	p.commits[named] = sha
	p.resolved[asked] = resolver.ResolvedRef{Ref: resolvedRef, SHA: sha}
	return sha, resolvedRef, nil
}

// FrozenProvider implements resolver.SourceProvider against a lockfile.
// It refuses to resolve any source whose (URL, Ref) pair is not pinned,
// and on cache miss it fetches the pinned SHA — never a fresh ref. Used
// by `agtk plan` (no network unless cache miss) and `agtk fetch`.
//
// A source is matched to its pin by lockfile.Lockfile.Lookup, which bridges
// the gap between a ref the config leaves empty and the branch name the
// lockfile records.
type FrozenProvider struct {
	cache *Cache
	lock  *lockfile.Lockfile
}

type srcKey struct {
	URL string
	Ref string
}

// NewFrozenProvider builds a provider over the given lockfile contents.
func NewFrozenProvider(cache *Cache, lock *lockfile.Lockfile) *FrozenProvider {
	return &FrozenProvider{cache: cache, lock: lock}
}

// Provide returns the cached worktree for the lockfile pin matching s.
// Errors with ErrPinNotFound if no pin matches, or lockfile.ErrSeveralRefs when
// s names no ref and no pin can be chosen for it. Hydrates the cache from
// the pinned SHA on miss; downstream rev-parse verifies the fetched
// commit is exactly the pin (ErrSHAMismatch on divergence).
func (p *FrozenProvider) Provide(s sourceref.Source) (fs.FS, resolver.ResolvedRef, error) {
	pin, err := p.lock.Lookup(s.URL, s.Ref)
	if err != nil {
		return nil, resolver.ResolvedRef{}, fmt.Errorf("%w: %s@%s", err, s.URL, s.Ref)
	}
	repoURL, subPath := splitURL(s.URL)
	if !p.cache.has(repoURL, pin.SHA) {
		if err := gitFetch(p.cache.ctx, repoURL, pin.Ref, pin.SHA, p.cache.shaDir(repoURL, pin.SHA)); err != nil {
			return nil, resolver.ResolvedRef{}, err
		}
	}
	fsys, err := p.cache.open(repoURL, pin.SHA, subPath)
	if err != nil {
		return nil, resolver.ResolvedRef{}, err
	}
	return fsys, resolver.ResolvedRef{Ref: pin.Ref, SHA: pin.SHA}, nil
}

// Hydrate fetches every pin that is not already present in the cache.
// Returns errors.Join of all per-pin failures.
func (p *FrozenProvider) Hydrate() error {
	var errs []error
	seen := make(map[string]bool, len(p.lock.Sources))
	for _, pin := range p.lock.Sources {
		repoURL, _ := splitURL(pin.URL)
		shaKey := repoURL + "@" + pin.SHA
		if seen[shaKey] {
			continue
		}
		seen[shaKey] = true
		if p.cache.has(repoURL, pin.SHA) {
			continue
		}
		if err := gitFetch(p.cache.ctx, repoURL, pin.Ref, pin.SHA, p.cache.shaDir(repoURL, pin.SHA)); err != nil {
			errs = append(errs, fmt.Errorf("hydrate %s@%s: %w", pin.URL, pin.Ref, err))
		}
	}
	return errors.Join(errs...)
}

// ErrPinNotFound is returned by FrozenProvider.Provide when the
// requested (URL, Ref) is not in the lockfile.
var ErrPinNotFound = lockfile.ErrNotPinned
