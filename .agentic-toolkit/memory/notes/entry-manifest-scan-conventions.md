---
name: entry-manifest-scan-conventions
kind: rationale
description: "The entry manifest composes only via stacks: plus a convention scan under root; a missing category dir or default context file is silently empty while a named but missing context: file is fatal, and scanned files win collisions and render last, ordered by filename."
anchors:
  - path: source/toolkit/internal/stack/entrymanifest.go
    blob: 43da08caa362
  - path: source/toolkit/internal/resolver/entryscan.go
    blob: 620242969e22
  - path: source/toolkit/internal/resolver/resolver.go
    blob: d9e6b778a2cb
  - path: source/toolkit/internal/adapters/claude/instructions.go
    blob: 0eacdb683976
  - path: source/toolkit/internal/adapters/codex/agentsmd.go
    blob: d2e1abfc1661
confidence: verified
---

- No per-category lists. `EntryManifest` composes through `Stacks []ExtendsRef`
  (`stack/entrymanifest.go`), so a bare name is rejected as in a stack's `extends:`. Anything else is
  found only by the directory scan in `resolver/entryscan.go`, under `root:`
  (default `.agentic-toolkit/definitions`).
- Asymmetric errors, deliberate: a missing category directory is treated as empty
  (`entryscan.go:156-157`), and so is the default context file `.agentic-toolkit/repo.md`
  (`:109-111`), but a `context:` the manifest *names* that is missing is an error (`:112-116`),
  because the manifest describes content the repo does not have.
- Two scanned files declaring one `name:` are refused (`entryscan.go:174-177`), and a review note under
  the repo's own root is refused outright (`refuseOwnNotes`, `:128`), since a branch could rewrite it.
- Render order of instructions (`claude/instructions.go:115-124`, `codex/agentsmd.go:25-34`):
  the context instruction first, then stack-named ones in plan order, then locally scanned ones
  last, sorted by `EntryPath` rather than declared name; a file's `name:` can sort opposite to its
  filename.
- Local content wins collisions: stacks load first (`entryscan.go:39-43`), then the scan goes through
  the same `merge` (`resolver.go:542`), and the entry's identifier `""` is appended to the visit order
  last (`entryscan.go:47`).
