package sourcestore

import (
	"errors"
	"fmt"
	"io/fs"
	"sort"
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
}

// NewLiveProvider returns a provider that resolves refs against the
// network and writes into cache.
func NewLiveProvider(cache *Cache) *LiveProvider {
	return &LiveProvider{cache: cache, resolved: map[srcKey]resolver.ResolvedRef{}}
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
		if err := gitFetch(repoURL, resolvedRef, sha, p.cache.shaDir(repoURL, sha)); err != nil {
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
// first time the pair is seen. An empty ref is remembered under the branch it
// resolved to as well, and takes that branch's earlier answer when there is
// one, so an empty ref and the default branch it names stand at one commit. A
// failed resolution is not remembered, so a later call asks again.
func (p *LiveProvider) resolve(repoURL, ref string) (sha, resolvedRef string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	asked := srcKey{URL: repoURL, Ref: ref}
	if rr, ok := p.resolved[asked]; ok {
		return rr.SHA, rr.Ref, nil
	}
	sha, resolvedRef, err = gitResolveRef(repoURL, ref)
	if err != nil {
		return "", "", fmt.Errorf("ls-remote %s: %w", repoURL, err)
	}
	named := srcKey{URL: repoURL, Ref: resolvedRef}
	rr, ok := p.resolved[named]
	if !ok {
		rr = resolver.ResolvedRef{Ref: resolvedRef, SHA: sha}
		p.resolved[named] = rr
	}
	p.resolved[asked] = rr
	return rr.SHA, rr.Ref, nil
}

// FrozenProvider implements resolver.SourceProvider against a lockfile.
// It refuses to resolve any source whose (URL, Ref) pair is not pinned,
// and on cache miss it fetches the pinned SHA — never a fresh ref. Used
// by `agtk plan` (no network unless cache miss) and `agtk fetch`.
//
// Source matching is exact-key first; when an incoming Source has an
// empty Ref, the provider falls back to the unique pin under the same
// URL. This bridges the gap between user-written empty refs in the
// config and the resolved branch name recorded in the lockfile.
type FrozenProvider struct {
	cache *Cache
	byKey map[srcKey]lockfile.ResolvedSource
	byURL map[string][]lockfile.ResolvedSource
}

type srcKey struct {
	URL string
	Ref string
}

// NewFrozenProvider builds a provider over the given lockfile contents.
func NewFrozenProvider(cache *Cache, lock *lockfile.Lockfile) *FrozenProvider {
	byKey := make(map[srcKey]lockfile.ResolvedSource, len(lock.Sources))
	byURL := make(map[string][]lockfile.ResolvedSource, len(lock.Sources))
	for _, s := range lock.Sources {
		byKey[srcKey{URL: s.URL, Ref: s.Ref}] = s
		byURL[s.URL] = append(byURL[s.URL], s)
	}
	return &FrozenProvider{cache: cache, byKey: byKey, byURL: byURL}
}

// Provide returns the cached worktree for the lockfile pin matching s.
// Errors with ErrPinNotFound if no pin matches. Hydrates the cache from
// the pinned SHA on miss; downstream rev-parse verifies the fetched
// commit is exactly the pin (ErrSHAMismatch on divergence).
func (p *FrozenProvider) Provide(s sourceref.Source) (fs.FS, resolver.ResolvedRef, error) {
	pin, ok := p.lookup(s)
	if !ok {
		return nil, resolver.ResolvedRef{}, fmt.Errorf("%w: %s@%s", ErrPinNotFound, s.URL, s.Ref)
	}
	repoURL, subPath := splitURL(s.URL)
	if !p.cache.has(repoURL, pin.SHA) {
		if err := gitFetch(repoURL, pin.Ref, pin.SHA, p.cache.shaDir(repoURL, pin.SHA)); err != nil {
			return nil, resolver.ResolvedRef{}, err
		}
	}
	fsys, err := p.cache.open(repoURL, pin.SHA, subPath)
	if err != nil {
		return nil, resolver.ResolvedRef{}, err
	}
	return fsys, resolver.ResolvedRef{Ref: pin.Ref, SHA: pin.SHA}, nil
}

func (p *FrozenProvider) lookup(s sourceref.Source) (lockfile.ResolvedSource, bool) {
	if pin, ok := p.byKey[srcKey{URL: s.URL, Ref: s.Ref}]; ok {
		return pin, true
	}
	if s.Ref != "" {
		return lockfile.ResolvedSource{}, false
	}
	// Empty cfg ref: accept the unique pin for this URL. Multiple pins
	// would be ambiguous — refuse rather than guess.
	pins := p.byURL[s.URL]
	if len(pins) == 1 {
		return pins[0], true
	}
	return lockfile.ResolvedSource{}, false
}

// Hydrate fetches every pin that is not already present in the cache.
// Returns errors.Join of all per-pin failures.
func (p *FrozenProvider) Hydrate() error {
	var errs []error
	seen := make(map[string]bool, len(p.byKey))
	// Ordered, because one sha pinned under two refs is fetched once and the
	// ref that fetch uses is whichever comes first. Left to map order, a pin
	// whose other ref has been deleted upstream fails on some runs and not
	// others, which is the hardest shape of failure to act on.
	for _, k := range sortedSrcKeys(p.byKey) {
		pin := p.byKey[k]
		repoURL, _ := splitURL(pin.URL)
		shaKey := repoURL + "@" + pin.SHA
		if seen[shaKey] {
			continue
		}
		seen[shaKey] = true
		if p.cache.has(repoURL, pin.SHA) {
			continue
		}
		if err := gitFetch(repoURL, pin.Ref, pin.SHA, p.cache.shaDir(repoURL, pin.SHA)); err != nil {
			errs = append(errs, fmt.Errorf("hydrate %s@%s: %w", pin.URL, pin.Ref, err))
		}
	}
	return errors.Join(errs...)
}

// ErrPinNotFound is returned by FrozenProvider.Provide when the
// requested (URL, Ref) is not in the lockfile.
var ErrPinNotFound = errors.New("source not pinned in lockfile")

// sortedSrcKeys renders a pin map's keys in a stable order.
func sortedSrcKeys(m map[srcKey]lockfile.ResolvedSource) []srcKey {
	out := make([]srcKey, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].URL != out[j].URL {
			return out[i].URL < out[j].URL
		}
		return out[i].Ref < out[j].Ref
	})
	return out
}
