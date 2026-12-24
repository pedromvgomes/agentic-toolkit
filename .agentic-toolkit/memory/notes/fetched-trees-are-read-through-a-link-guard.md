---
name: fetched-trees-are-read-through-a-link-guard
kind: invariant
description: Fetched source is read only through a link guard at the worktree root; local trees are not, so bundle companions are resolved through linkfs in both but a linked directory above a local bundle is still followed.
anchors:
  - path: source/toolkit/internal/linkfs/linkfs.go
    blob: 39491cedafa7
  - path: source/toolkit/internal/sourcestore/cache.go
    blob: 0aea077f0c55
  - path: source/toolkit/internal/sourcestore/linkguard.go
    blob: 18df324c157e
  - path: source/toolkit/internal/sourcestore/cacheonly.go
    blob: 07ed38d65280
  - path: source/toolkit/internal/adapters/fsops/fsops.go
    blob: c77aebbe5190
confidence: verified
---

`os.DirFS` follows links, so a link a publisher commits could read any file the operator can.

- **Fetched, general:** `source/toolkit/internal/sourcestore/cache.go:95` wraps the worktree in
  `guardLinks`. Reads go to the canonical name `linkfs.Resolve` returns
  (`source/toolkit/internal/linkfs/linkfs.go:44`): only a relative link that stays in the tree,
  avoids `.git` and ends at a regular file is dereferenced, within `MaxHops` (8).
- **Fetched, review notes:** `CacheOnlyProvider.openGuarded` (`cacheonly.go:59-61`) uses the strict
  `refuseLinks`: every link is refused, because the content goes to a model as written
  (`linkguard.go:35-37`).
- **Copy actions:** `BuildActionOps` refuses any link on the path or in the tree
  (`source/toolkit/internal/adapters/fsops/fsops.go:178`, `:192`, `:222`).
- **Bundles, local and fetched alike:** `BuildBundleOps` refuses a linked bundle directory
  (`fsops.go:105-110`) and resolves a linked companion with `linkfs.Resolve` in the repository
  (`:153-161`), so a link to a sibling skill's file renders that file's bytes.

The gap: a local `RepoFS` is a plain `os.DirFS` (`fsops.go:101-102`), and the `Lstat` covers only the
bundle directory itself, so a link at a directory above a local bundle is followed.

A guard must keep implementing `Lstat` and `ReadLink` (`linkguard.go:181-193`): callers record a link
as a link through them. `bump` has its own guard, see
[[bump-source-trees-are-link-guarded-and-file-origins-are-exact]].
