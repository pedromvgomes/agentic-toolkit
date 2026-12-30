---
name: unlisted-definitions-are-invisible-to-render
kind: invariant
description: No render path enumerates a catalog, so a catalog definition no stack lists is never opened or reported; only the repo's own local root (.agentic-toolkit/definitions) is scanned.
anchors:
  - path: source/toolkit/internal/resolver/*.go
    matches:
      - path: source/toolkit/internal/resolver/entryscan.go
        blob: 65787c8450aa
      - path: source/toolkit/internal/resolver/localstacks.go
        blob: fee4702ec599
      - path: source/toolkit/internal/resolver/notes.go
        blob: f0ac2030f07e
      - path: source/toolkit/internal/resolver/provider.go
        blob: c9e7b0058579
      - path: source/toolkit/internal/resolver/requires.go
        blob: 4697fbe8480b
      - path: source/toolkit/internal/resolver/resolver.go
        blob: 98676a67b5c1
      - path: source/toolkit/internal/resolver/samefs_internal_test.go
        blob: 0d6e0e8108f8
      - path: source/toolkit/internal/resolver/sources.go
        blob: 8b25efdbc25e
      - path: source/toolkit/internal/resolver/sources_internal_test.go
        blob: 90f60df06cef
      - path: source/toolkit/internal/resolver/types.go
        blob: b3d3d5d527f0
  - path: source/toolkit/internal/definitions/walk.go
    blob: db89875871f5
  - path: source/toolkit/internal/bump/scan.go
    blob: 0a15b1ad2e2d
confidence: verified
---

A definition reaches a render in one of three ways:

1. A stack entry. `loadStack` iterates `st.EntriesFor(cat)` for each category
   (`source/toolkit/internal/resolver/resolver.go:422`) and each entry addresses one file, through
   `resolveBare`, `resolvePath` or `resolveURL` (`:766`, `:779`, `:796`).
2. A `requires:` on an already-resolved definition: `pullOne` in
   `source/toolkit/internal/resolver/requires.go` resolves each through the same `resolveBare` — a
   name, not a scan.
3. The entry manifest's own convention root, which *is* a directory scan: `scanEntryRoot`
   (`source/toolkit/internal/resolver/entryscan.go:61`) takes every definition under `root:`, default
   `.agentic-toolkit/definitions`. See [[entry-manifest-scan-conventions]].

None of them enumerates a **catalog** (`.agentic-toolkit/catalog`). So
`.agentic-toolkit/catalog/skills/foo/SKILL.md` can exist, parse cleanly, and be listed by nothing:
`agtk render` will not open it and will not mention it. Adding a file to the catalog is not adding a
definition; listing it in a stack is. A file under the local root needs no listing.

Two functions do enumerate a catalog, and neither is on the render path. `WalkCatalog`
(`source/toolkit/internal/definitions/walk.go:32`) is called only from
`source/toolkit/internal/definitions/tests/`, where `catalog_refs_test.go` checks the real catalog's
references. `ResolveCatalog` (`resolver.go:43`) has one non-test caller, the definition count of the
bump scan (`source/toolkit/internal/bump/scan.go:362`).

The resolver anchor is a glob because the claim quantifies: what falsifies it is a discovery pass that
does not exist yet, most likely a new file in that package (docs/adr/0005).
