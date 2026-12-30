---
name: local-review-needs-a-lockfile
kind: gotcha
description: agtk code-review run fails with "source not pinned in lockfile" in a fresh worktree of this repo, because the manifest names a remote stack and lock.yaml is gitignored; run agtk sync first.
anchors:
  - path: source/toolkit/internal/cli/codereview_stacknotes.go
    blob: 58538e4fd142
  - path: source/toolkit/internal/sourcestore/cacheonly.go
    blob: c1293fc6670b
  - path: .gitignore
    blob: 8417fc12fc7b
  - path: .agentic-toolkit/manifest.yaml
    blob: 9963c0fc94ad
confidence: verified
---

Before any reviewer runs, a review resolves the stacks the base's entry manifest names, for their
review notes, through a provider that never fetches
(`source/toolkit/internal/cli/codereview_stacknotes.go:93`). A base that commits no lockfile falls
back to the working tree's, and a missing one reads as empty (`:211`, `:241-260`), so the first
remote stack fails as unpinned (`source/toolkit/internal/sourcestore/cacheonly.go:42`) and the
command exits 1 with no verdict.

This repo is that case: `.agentic-toolkit/manifest.yaml:7` names the toleo stack and `.gitignore:26`
ignores `.agentic-toolkit/lock.yaml`, so a new worktree has none. `agtk sync` writes it; a copy from
another checkout with an identical manifest works too, on a machine whose source cache holds the pin.
