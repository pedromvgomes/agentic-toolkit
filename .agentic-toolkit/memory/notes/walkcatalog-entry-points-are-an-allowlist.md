---
name: walkcatalog-entry-points-are-an-allowlist
kind: gotcha
description: WalkCatalog silently skips a category isEntryPoint has no case for, so a new definition category missing there shows up as catalog tests reporting that a stack entry does not resolve.
anchors:
  - path: source/toolkit/internal/definitions/walk.go
    blob: db89875871f5
  - path: source/toolkit/internal/definitions/tests/catalog_refs_test.go
    blob: 670d30eb41c9
confidence: verified
---

`isEntryPoint` (`source/toolkit/internal/definitions/walk.go:76`) decides per category which files
are definitions. A category with no case falls through to `return false` (`:96`), so `WalkCatalog`
(`:32`) returns nothing for it and raises no error.

`WalkCatalog` is called only from tests, so rendering is unaffected and the failure appears
elsewhere: `TestStackManifestsResolve`
(`source/toolkit/internal/definitions/tests/catalog_refs_test.go:83`) checks stack entries against
names taken from it, and a stack entry of the unlisted category fails there although its file
exists. Add the case in `walk.go` when adding a category.
