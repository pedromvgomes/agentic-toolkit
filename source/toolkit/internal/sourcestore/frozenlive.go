package sourcestore

import (
	"io/fs"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
)

// LockFirstProvider implements resolver.SourceProvider for an ephemeral
// stack's walk (ADR 0038): a source the lockfile pins is served at its pin,
// exactly as FrozenProvider serves it, and any other is resolved against the
// remote as it is now and marked Live. Matching is FrozenProvider's, on the
// URL as given, so a sub-path of a pinned repository the lockfile does not
// name is unpinned and resolves live.
//
// An entry manifest's walk never takes this provider: a ref the entry
// manifest composes is pinned or the render fails, and only refs reached
// through an ephemeral stack may resolve live.
type LockFirstProvider struct {
	pins   *FrozenProvider
	remote *LiveProvider
}

var _ resolver.SourceProvider = (*LockFirstProvider)(nil)

// NewLockFirstProvider builds a provider over the given lockfile contents
// that falls back to the network for what it does not pin.
func NewLockFirstProvider(cache *Cache, lock *lockfile.Lockfile) *LockFirstProvider {
	return &LockFirstProvider{pins: NewFrozenProvider(cache, lock), remote: NewLiveProvider(cache)}
}

// Provide serves s at its lockfile pin when one matches, and otherwise
// resolves it live with ResolvedRef.Live set.
func (p *LockFirstProvider) Provide(s sourceref.Source) (fs.FS, resolver.ResolvedRef, error) {
	if _, err := p.pins.lock.Lookup(s.URL, s.Ref); err == nil {
		return p.pins.Provide(s)
	}
	return p.ProvideLive(s)
}

// ProvideLive resolves s against the remote without consulting the
// lockfile, with ResolvedRef.Live set. A stack named on the command line is
// fetched this way: the person named it for this run, so what the lockfile
// pins for the same ref is not what they asked for.
func (p *LockFirstProvider) ProvideLive(s sourceref.Source) (fs.FS, resolver.ResolvedRef, error) {
	fsys, rr, err := p.remote.Provide(s)
	if err != nil {
		return nil, resolver.ResolvedRef{}, err
	}
	rr.Live = true
	return fsys, rr, nil
}
