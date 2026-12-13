---
about: "A cached remote worktree dereferences only a relative in-tree link that ends at a regular file, because Cache.open wraps it in guardLinks over linkfs.Resolve; CacheOnlyProvider refuses every link; a skill bundle walk resolves companion links the same way in local content too, but a link above a local bundle directory is still followed"
saw:
  - source/toolkit/internal/linkfs/linkfs.go
  - source/toolkit/internal/sourcestore/cache.go
  - source/toolkit/internal/sourcestore/linkguard.go
  - source/toolkit/internal/sourcestore/cacheonly.go
  - source/toolkit/internal/adapters/fsops/fsops.go
---

- `linkfs.Resolve` walks a name from the tree root with `Lstat`, replaces each link by its target joined lexically to the link's own (link-free) directory, and returns a canonical name that passes through no link. It refuses an empty or absolute target, a target that leaves the root (`fs.ValidPath` fails), more than `MaxHops` (8) links in one resolution, which covers cycles, and a resolution through a link that ends at anything but a regular file. A name with no link on it may end at a directory.
- `Cache.open` in `cache.go` returns `guardLinks(os.DirFS(dir))` at the worktree root, below `fs.Sub`, so every component of the sub-path is resolved on each read as well as the name read. `Open`, `ReadFile`, `ReadDir` and `Stat` read the canonical name `linkfs.Resolve` returns, never the link path, so `os.DirFS`'s own link-following is never relied on. `LiveProvider`, `FrozenProvider`, `LockFirstProvider` and the prober all serve through it, so a read of fetched third-party content reaches nothing outside the worktree and opens nothing that is neither a regular file nor a directory.
- `CacheOnlyProvider.openGuarded` in `cacheonly.go` wraps the same worktree in `refuseLinks`, the strict guard: every link is refused, even one inside the worktree, because what it serves (review notes) is handed to reviewers as written.
- Both guards implement `Lstat` and `ReadLink`: a link on the last path component is described, never followed, and a link before it is refused. `bump check` records a link in a locked bundle by its target text through them, so a guard without them turns every link into a pin error.
- `BuildBundleOps` in `fsops.go` refuses a symbolic link as the bundle directory (an `Lstat` of the walk root, because `fs.WalkDir` follows a link at its root). A companion that is a link is resolved with `linkfs.Resolve` in `RepoFS` at `path.Join(SourceDir, companion)`, so a link to a sibling skill's file resolves, and only the canonical file is read; this holds for local and fetched bundles alike. `BuildActionOps` refuses any link on a copy action's path. A link at a directory above a local bundle (such as `.agentic-toolkit/definitions/skills`) is still followed because local trees are read through an unguarded `os.DirFS`.
- The published catalog holds no symlinks: `pr-review-resolver/references/findings.md` is a byte-identical copy of the `panel-code-review` one, kept equal by `TestTheSharedFindingsFormatIsIdenticalInEverySkillThatShipsIt`. Catalog commits that ship it as a relative link to that sibling render the same bytes.
