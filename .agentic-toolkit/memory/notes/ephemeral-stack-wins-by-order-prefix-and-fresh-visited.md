---
name: ephemeral-stack-wins-by-order-prefix-and-fresh-visited
kind: invariant
description: "A --with stack beats the repo's own definitions only because its closure is walked after the entry manifest, under a with[i]: identifier prefix and fresh visited sets; dropping any of the three silently loses overrides."
anchors:
  - path: source/toolkit/internal/resolver/resolver.go
    blob: d9e6b778a2cb
  - path: source/toolkit/internal/resolver/types.go
    blob: 4c7777061eff
  - path: source/toolkit/internal/adapters/claude/diff.go
    blob: 2c005d3f85ae
  - path: source/toolkit/internal/adapters/claude/render.go
    blob: 2d8567878d6d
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

A re-applied closure displaces its own earlier copy. `sameDefinition` (`:636`) marks that override so
`Plan.EphemeralCollisions` (`types.go:148`) leaves it out of the report; for a local source it
compares the `fs.FS` by identity (`sameFS`, `resolver.go:656`), since two filesystems can hold
different files at one relative path.

`claude.Diff` does not compare settings.json or CLAUDE.md content
(`source/toolkit/internal/adapters/claude/diff.go:63-66`), so an ephemeral stack that only adds to
those leaves no file drift. The `Ephemeral` marker in the render manifest (`render.go:134-135`,
read at `diff.go:89`) is what makes `agtk status` report it. See
[[only-an-ephemeral-walk-resolves-live]].
