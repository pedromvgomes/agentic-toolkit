---
about: "Every read of a cached remote worktree refuses symlinks, because Cache.open wraps the worktree in guardLinks; a skill bundle walk refuses links in local content too, but a link above a local bundle directory is still followed"
saw:
  - source/toolkit/internal/sourcestore/cache.go
  - source/toolkit/internal/sourcestore/linkguard.go
  - source/toolkit/internal/sourcestore/cacheonly.go
  - source/toolkit/internal/adapters/fsops/fsops.go
---

- `Cache.open` in `cache.go` returns `guardLinks(os.DirFS(dir))` at the worktree root, below `fs.Sub`, so every component of the sub-path is checked on each read as well as the name read. `LiveProvider`, `FrozenProvider`, `LockFirstProvider` and the prober all serve through it, so no read of fetched third-party content follows a symlink or opens anything that is neither a regular file nor a directory. `CacheOnlyProvider.openGuarded` in `cacheonly.go` wraps the same worktree the same way.
- `linkGuard` (`linkguard.go`) also implements `Lstat` and `ReadLink`: a link on the last path component is described, never followed, and a link before it is refused. `bump check` records a link in a locked bundle by its target text through them, so a guard without them turns every link into a pin error.
- `BuildBundleOps` in `fsops.go` refuses a symbolic link as the bundle directory (an `Lstat` of the walk root, because `fs.WalkDir` follows a link at its root) and as any entry beneath it, for local and fetched bundles alike. Local trees are read through an unguarded `os.DirFS`, so a link at a directory above the bundle (such as `.agentic-toolkit/definitions/skills`) is still followed; that gap is tracked in issue 431.
- A published catalog therefore holds no symlinks: `pr-review-resolver/references/findings.md` is a byte-identical copy of the `panel-code-review` one, kept equal by `TestTheSharedFindingsFormatIsIdenticalInEverySkillThatShipsIt`.
