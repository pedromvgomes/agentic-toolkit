---
about: "an ephemeral stack wins because its closure is appended to StackOrder after the entry manifest's empty identifier, under a with[i]: prefix and a fresh visited set; status sees it only through a sidecar marker"
saw:
  - source/toolkit/internal/resolver/resolver.go
  - source/toolkit/internal/resolver/types.go
  - source/toolkit/internal/adapters/fsops/fsops.go
  - source/toolkit/internal/adapters/claude/diff.go
  - source/toolkit/internal/cli/render_with.go
---

- `resolver.ResolveWith` (resolver.go) walks each ephemeral stack after `loadEntry` through
  `loadEphemeral`, so its closure identifiers land in `traversalState.order` after the entry
  manifest's `""` and `collectSettingFragments`, which indexes `Plan.StackOrder`, lets it win with no
  adapter change.
- Every identifier in an ephemeral closure carries a `with[i]:` prefix (`stackCtx.IDPrefix`) and the
  walk starts with fresh `visited`/`inDFS` sets. Without the prefix a stack path would alias the entry
  manifest's `local:<path>` identifier; without the fresh sets a stack the entry manifest already
  composes would be skipped and its definitions would not re-win over same-named local ones.
- A re-applied closure displaces its own earlier copy. `sameDefinition` marks that override
  `SameDefinition`, and `Plan.EphemeralCollisions` (types.go) and `reappliedOverEntry`
  (cli/render_with.go) leave it out of the report; for a local source it compares the `fs.FS` by
  identity, since two filesystems can hold different files at one relative path.
- `Plan.Sources` includes URL sources reached only through an ephemeral stack, so a plan from
  `ResolveWith` must never be written as a lockfile; `runRender` writes neither manifest nor lockfile.
- `claude.Diff` does not byte-diff settings.json, CLAUDE.md or .mcp.json, so a stack that only adds to
  those leaves no drift. `ManifestState.Ephemeral` (fsops.go) in the Claude sidecar, rewritten by every
  non-dry render, is what makes `agtk status` report it, and a plain render clears it.
