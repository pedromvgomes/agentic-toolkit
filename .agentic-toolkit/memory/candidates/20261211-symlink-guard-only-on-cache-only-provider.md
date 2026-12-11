---
about: "Only the cache-only provider the review uses refuses symlinks in a cached remote stack; render and sync read the same worktree through an unguarded os.DirFS"
saw:
  - source/toolkit/internal/sourcestore/cacheonly.go
  - source/toolkit/internal/sourcestore/linkguard.go
  - source/toolkit/internal/sourcestore/cache.go
  - source/toolkit/internal/sourcestore/provider.go
---

`CacheOnlyProvider.openGuarded` in `cacheonly.go` wraps the cached worktree in `guardLinks` at the worktree root, below `fs.Sub`, so every component of the sub-path is checked on each read as well as the name read. A symlink or any entry that is neither a regular file nor a directory is refused.

`Cache.open` in `cache.go` returns a plain `os.DirFS` over the same worktree, and `FrozenProvider.Provide` and `LiveProvider.Provide` in `provider.go` serve it. `render`, `sync`, `plan`, `fetch` and `status` read remote stacks that way, so a symlink a publisher committed is followed there. Guarding `Cache.open` would change what every consumer can render, since a stack shipping in-repo symlinks would stop rendering, so a change to it needs its own decision.
