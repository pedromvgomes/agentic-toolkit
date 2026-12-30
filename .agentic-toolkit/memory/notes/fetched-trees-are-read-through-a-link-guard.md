---
name: fetched-trees-are-read-through-a-link-guard
kind: invariant
description: Fetched and local project trees are both read through a link guard; review notes and copy actions refuse every link, while in-tree links to regular files are otherwise dereferenced.
anchors:
  - path: source/toolkit/internal/linkfs/linkfs.go
    blob: df97bbdd6159
  - path: source/toolkit/internal/sourcestore/cache.go
    blob: be75f18a49d5
  - path: source/toolkit/internal/sourcestore/linkguard.go
    blob: 8f302a1fda3d
  - path: source/toolkit/internal/sourcestore/cacheonly.go
    blob: c1293fc6670b
  - path: source/toolkit/internal/sourcestore/tracked.go
    blob: d62a34037a39
  - path: source/toolkit/internal/cli/projectfile.go
    blob: 487a7cd2e8d8
  - path: source/toolkit/internal/adapters/fsops/fsops.go
    blob: d07cddc19ada
confidence: verified
---

`os.DirFS` follows links, so a link a publisher or branch commits could read any file the operator can.

- **Fetched, general:** `source/toolkit/internal/sourcestore/cache.go:112` wraps the worktree in `GuardLinks`. Reads go
  to the canonical name `linkfs.Resolve` returns (`source/toolkit/internal/linkfs/linkfs.go:47`): only a relative link
  that stays in the tree, avoids `.git` and ends at a regular file is dereferenced, within `MaxHops` (`:29`).
- **Local project tree:** `projectTree` (`source/toolkit/internal/cli/projectfile.go:61-80`), used by `lock.go:172` and
  `render_with.go:273`, is guarded too. Inside a git repository it is `GuardTracked`, which also refuses to read a file
  git does not track (`sourcestore/tracked.go:14-34`).
- **Fetched, review notes:** `CacheOnlyProvider.openGuarded` (`cacheonly.go:65`) uses the strict `refuseLinks`: every
  link is refused, because the content goes to a model as written (`linkguard.go:36-38`).
- **Copy actions:** `BuildActionOps` refuses any link on the path or in the tree
  (`source/toolkit/internal/adapters/fsops/fsops.go:237`, `:268`, `:291`).
- **Bundles:** `BuildBundleOps` refuses a linked bundle directory (`fsops.go:141-147`) and resolves a linked companion
  with `linkfs.Resolve` in the repository (`:202`), so a link to a sibling skill's file renders that file's bytes.

A linked directory above a bundle is not followed by `Lstat`: the guard's `check` refuses a name reached through one
(`linkguard.go:78-101`).

A guard must keep implementing `Lstat` and `ReadLink` (`linkguard.go:189-199`): callers record a link as a link through
them. `bump` has its own guard, see [[bump-source-trees-are-link-guarded-and-file-origins-are-exact]].
