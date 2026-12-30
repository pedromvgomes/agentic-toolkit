---
name: only-an-ephemeral-walk-resolves-live
kind: invariant
description: In render, only a --with stack's walk may resolve a ref live, through a provider swapped in for that walk; one composite provider for the whole render would let an unpinned entry ref bypass the lockfile.
anchors:
  - path: source/toolkit/internal/resolver/resolver.go
    blob: 98676a67b5c1
  - path: source/toolkit/internal/resolver/sources.go
    blob: 8b25efdbc25e
  - path: source/toolkit/internal/resolver/types.go
    blob: b3d3d5d527f0
  - path: source/toolkit/internal/sourcestore/frozenlive.go
    blob: fc8bc163ad55
  - path: source/toolkit/internal/cli/render_with.go
    blob: bd4ccfd84bde
confidence: verified
---

- `loadEphemeral` swaps `traversalState.provider` for that stack's own and restores it after
  (`source/toolkit/internal/resolver/resolver.go:255-257`). The entry manifest's walk keeps its
  frozen provider, so an unpinned entry ref still fails.
- `LockFirstProvider.Provide` (`source/toolkit/internal/sourcestore/frozenlive.go:36`) serves a
  lockfile pin when one matches and otherwise resolves live, marking `ResolvedRef.Live`.
- The `--with` URL itself skips the lock: `render_with.go:222` calls `ProvideLive`, so a ref typed on
  the command line is what it is now even when the lockfile pins it.
- One `(URL, ref)` can therefore stand at two commits in one plan. `srcKey` is
  `(URL, Ref, SHA, Live)` (`source/toolkit/internal/resolver/sources.go:15-18`); keying on the ref
  alone would misreport one of them.
- `Plan.Lockfile()` drops live sources and errors on one non-live `(URL, Ref)` at two commits
  (`source/toolkit/internal/resolver/types.go:379-403`).

See [[only-lock-resolves-refs]] for the general rule this is the exception to, and
[[ephemeral-stack-wins-by-order-prefix-and-fresh-visited]].
