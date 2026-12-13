---
about: "Only the ephemeral (--with) walk may resolve live: it carries its own lock-first provider, a --with URL itself skips the lock, and the source table is keyed by commit and live marker so one (URL, ref) can sit at two commits"
saw:
  - source/toolkit/internal/resolver/resolver.go
  - source/toolkit/internal/resolver/sources.go
  - source/toolkit/internal/resolver/types.go
  - source/toolkit/internal/sourcestore/frozenlive.go
  - source/toolkit/internal/sourcestore/provider.go
  - source/toolkit/internal/cli/render_with.go
---

- `loadEphemeral` in `resolver.go` swaps `traversalState.provider` for `EphemeralStack.Provider` for that stack's walk only and restores it after, so the entry manifest's walk keeps `FrozenProvider` and an unpinned entry ref still fails with the not-pinned error. A single composite provider for the whole render would let an unpinned entry ref resolve live and break the lockfile guarantee.
- `LockFirstProvider` (`frozenlive.go`) serves a lockfile pin when one matches (FrozenProvider's own `lookup`, full URL, empty ref served from the URL's unique pin) and otherwise resolves live and marks `ResolvedRef.Live`. `ProvideLive` skips the lock: the `--with` URL itself is fetched through it from `render_with.go`, so a ref typed on the command line is what it is now even when the lockfile pins it.
- `srcKey` in `sources.go` is `(URL, Ref, SHA, Live)`, so a live top-level stack and the entry's locked pin of the same `(URL, ref)` both stay in the plan; `PlannedDefinition.SourceSHA` and `SourceLive` find the right one. `Plan.Lockfile()` leaves live sources out and errors on one non-live `(URL, Ref)` at two commits.
- `LiveProvider.resolve` in `provider.go` remembers each `(repository, ref)` for the provider's lifetime, so `agtk lock` resolves one ref to one commit per run even when the remote moves between two entries naming it.
- `execcontent.Detect` also counts an agent whose Codex `sandbox_mode` is anything but read-only, because the Codex adapter writes it verbatim; the `--with` gate decides what to confirm through `Detect` alone.
