---
name: render-refuses-files-it-does-not-track
kind: invariant
description: A file on disk that is absent from .agtk-manifest.json is treated as user-owned, and render refuses rather than overwrite it.
anchors:
  - path: source/toolkit/internal/adapters/fsops/fsops.go
    blob: c77aebbe5190
  - path: source/toolkit/internal/adapters/claude/render.go
    blob: 2d8567878d6d
confidence: verified
---

Whole-owned outputs (skills, agents, commands, rules) are tracked in a sidecar manifest whose
fixed name is `ManifestFileName = ".agtk-manifest.json"`
(`source/toolkit/internal/adapters/fsops/fsops.go:467`), written under the tracked root.
Membership in that manifest is what grants agtk permission to overwrite: `DetectCollisions`
(`fsops.go:305`) errors on any op whose path exists on disk but is untracked — "exists and is not
tracked by agtk; rerun with --force to overwrite" (`:312`). The refusal is gated on `!opts.Force`
in `Render` (`source/toolkit/internal/adapters/claude/render.go:97`), before any write.

The consequence that bites: deleting the manifest does not reset state, it *escalates* it —
every previously rendered file becomes a collision. Recovering means `--force`, not a
re-render.

This machinery is **not** claude-specific. It lives in `internal/adapters/fsops` and is shared
by every platform adapter; an adapter supplies only its error prefix via `fsops.New(prefix)`
(`fsops.go:54`) plus its category-to-directory mapping. The codex adapter tracks under
`<ProjectRoot>/.agents/`.

Two other ownership models coexist under the same scope root and do not work this way:
CLAUDE.md is region-owned between `<!-- BEGIN AGTK MANAGED -->` / `<!-- END AGTK MANAGED -->`
markers, and settings.json / .mcp.json are key-owned via `_meta.agtk.managed`. All three are
laid out in the package doc of `source/toolkit/internal/adapters/claude/render.go`.
