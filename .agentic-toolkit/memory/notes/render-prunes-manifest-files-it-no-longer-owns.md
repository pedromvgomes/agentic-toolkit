---
name: render-prunes-manifest-files-it-no-longer-owns
kind: invariant
description: Render deletes every path the previous manifest tracked that this render did not produce, so dropping a definition needs no cleanup step.
anchors:
  - path: source/toolkit/internal/adapters/claude/render.go
    blob: 9db7a849ccb8
  - path: source/toolkit/internal/adapters/codex/render.go
    blob: d7a33fb76428
  - path: source/toolkit/internal/adapters/fsops/fsops.go
    blob: d07cddc19ada
confidence: verified
---

`Render` (`source/toolkit/internal/adapters/claude/render.go:99`) reads the previous manifest
(`wholeOps.ReadManifest`), applies the current plan's whole-owned ops into a fresh `newManifest`, then
diffs old against new (`wholeOps.RemoveStale`). The diff is `fsops.Ops.RemoveStale`
(`source/toolkit/internal/adapters/fsops/fsops.go:507`), shared with the codex adapter
(`source/toolkit/internal/adapters/codex/render.go:93`): it removes what the new manifest no longer
tracks and reports `removed <path>` (`fsops.go:525-526`).

Consequence: removing a definition from the catalog and from every stack that listed it is
sufficient by itself — the consumer's next `agtk render` deletes the artifact. No cleanup
command exists, and none is needed.

Three limits. It fires only on a real render against a manifest that already tracked the file,
so a consumer who never re-renders keeps the stale artifact indefinitely. It reaches only
paths agtk owned: a file the user created out-of-band under `.claude/` is never touched, see
[[render-refuses-files-it-does-not-track]]. And a manifest key that resolves *outside* the
render root is not deleted; the manifest's keys are untrusted input. `RemoveStale` refuses a non-local key
(`fsops.go:514-516`, `localKey`), and before any of it runs `Preflight` resolves the links on each tracked name's parent
and refuses one that leaves the project or enters `.git` (`fsops/preflight.go:43-72`), because a symlinked ancestor
escapes a purely lexical check just as `..` does.
