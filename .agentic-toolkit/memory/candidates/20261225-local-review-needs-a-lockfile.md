---
about: "a local review refuses to start in a checkout with no lockfile, which a fresh worktree of this repo is"
saw:
  - source/toolkit/internal/cli/codereview_stacknotes.go
  - source/toolkit/internal/sourcestore/provider.go
  - .gitignore
---

`agtk code-review run` resolves the stacks the entry manifest names, for their review notes, before any
reviewer runs (codereview_stacknotes.go:89), through a provider that never fetches. This repo's manifest
names a remote stack and gitignores `.agentic-toolkit/lock.yaml`, so a new worktree fails with
`source not pinned in lockfile` (provider.go:185) and exits 1 with no verdict. `agtk sync` writes the
lockfile; one from another checkout with an identical manifest works too.
