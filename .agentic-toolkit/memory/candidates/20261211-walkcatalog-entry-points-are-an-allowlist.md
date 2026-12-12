---
about: "WalkCatalog silently skips a category that isEntryPoint has no case for, so a new definition category must be added there or the catalog never lists it"
saw:
  - source/toolkit/internal/definitions/walk.go
  - source/toolkit/internal/definitions/tests/catalog_refs_test.go
  - source/toolkit/internal/definitions/tests/review_note_test.go
---

`isEntryPoint` in `walk.go` decides, per category, which files under a category directory are definitions: `<name>/SKILL.md` for a skill, a flat `.md` for a rule, an instruction or a review note, a flat `.yaml` for a hook. A category with no case returns `false` for every file, so `WalkCatalog` returns nothing for it and raises no error.

The failure shows up elsewhere. `TestStackManifestsResolve` in `catalog_refs_test.go` builds its index of catalog names from `WalkCatalog`, so a stack entry naming a definition of the unlisted category reports "does not resolve" although the file exists.