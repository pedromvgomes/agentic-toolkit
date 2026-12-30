---
name: ephemeral-stack-wins-by-order-prefix-and-fresh-visited
kind: invariant
description: "A --with stack beats the repo's own definitions only because its closure is walked after the entry manifest, under a with[i]: identifier prefix and fresh visited sets; dropping any of the three silently loses overrides."
anchors:
  - path: source/toolkit/internal/resolver/resolver.go
    blob: 98676a67b5c1
  - path: source/toolkit/internal/resolver/types.go
    blob: b3d3d5d527f0
  - path: source/toolkit/internal/adapters/claude/diff.go
    blob: 345898ec48ad
  - path: source/toolkit/internal/adapters/claude/render.go
    blob: 9db7a849ccb8
confidence: verified
---

`resolveEntryManifestWith` walks each ephemeral stack after `loadEntry`
(`source/toolkit/internal/resolver/resolver.go:124-127`), so its identifiers land last in
`Plan.StackOrder`. Settings are merged by that index, so an ephemeral setting wins with no adapter
change ([[settings-merge-is-shallow-last-wins]]).

In `loadEphemeral` (`resolver.go:226`):

- `with[<index>]:` prefixes every identifier in the closure (`:262`). Without it a stack path would
  alias the entry manifest's `local:<path>` identifier.
- `visited` and `inDFS` start empty (`:263-264`). Without that, a stack the entry manifest already
  composes is skipped and its definitions do not win over same-named local ones.

A re-applied closure displaces its own earlier copy. `sameDefinition` (`:623`) marks that override so
`Plan.EphemeralCollisions` (`types.go:148`) leaves it out of the report; for a local source it
compares the `fs.FS` by identity (`sameFS`, `resolver.go:643`), since two filesystems can hold
different files at one relative path.

`claude.Diff` does not compare settings.json or CLAUDE.md content
(`source/toolkit/internal/adapters/claude/diff.go:47-50`), so an ephemeral stack that only adds to
those leaves no file drift. The `Ephemeral` marker in the render manifest (`render.go:136-137`,
read at `adapters/fsops/drift.go:53`) is what makes `agtk status` report it. See
[[only-an-ephemeral-walk-resolves-live]].
