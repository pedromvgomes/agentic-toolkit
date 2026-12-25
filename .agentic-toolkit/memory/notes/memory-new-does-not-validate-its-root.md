---
name: memory-new-does-not-validate-its-root
kind: invariant
description: memory.New accepts an absolute or climbing root; confinement lives in ValidateRoot, which only the CLI's store lookup and the claude adapter call.
anchors:
  - path: source/toolkit/internal/memory/store.go
    blob: b4199e58d008
  - path: source/toolkit/internal/cli/memory.go
    blob: 3f9810d193c3
  - path: source/toolkit/internal/curator/curator.go
    blob: 36f18e76803b
  - path: source/toolkit/internal/memory/hits.go
    blob: 55841d9cd15f
  - path: source/toolkit/internal/memory/tests/index_lint_test.go
    blob: ae7bcd76666c
confidence: verified
---

`memory.New(projectRoot, root)` (`source/toolkit/internal/memory/store.go:31-39`) joins a relative root onto
`projectRoot` and takes an absolute root as-is. It checks nothing — it only records whether
the root was given explicitly (`RootIsExplicit`, `store.go:26`).

The confinement rule lives in `ValidateRoot` (`store.go:46-57`), a free function that rejects an
absolute root and one climbing out with `..`: the store is meant to be committed and to travel
with its branch, and either shape silently defeats both. Nothing else about the shape is checked,
so any plain relative path is accepted; `docs/memory` is in the accepted set of
`TestValidateRootRejectsEscapes` (`source/toolkit/internal/memory/tests/index_lint_test.go:318`).

There are two non-test construction sites:

- `source/toolkit/internal/cli/memory.go:160`, right after `ValidateRoot(root)` at `:157`;
- `source/toolkit/internal/curator/curator.go:579`, which does **not** validate. It is safe only
  because the CLI hands it `store.Root` from the first site (`cli/memory.go:1218`, `:1239`), which is
  why `New` has to keep accepting an absolute root.

So folding the check into `New` as written would break the curator. A new site that passes a
manifest-supplied `memory.root` and skips `ValidateRoot` gets a Store rooted outside the repo, and
everything follows: `Scaffold`, `WriteIndex` and `Stamp` write there, and `RecordHit`'s
`ensureGitignore` (`source/toolkit/internal/memory/hits.go:136`) writes there as a side effect of a
plain read.
