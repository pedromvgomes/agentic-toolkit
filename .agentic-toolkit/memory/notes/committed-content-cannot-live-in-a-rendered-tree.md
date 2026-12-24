---
name: committed-content-cannot-live-in-a-rendered-tree
kind: rationale
description: Committed, hand-maintained files must sit outside every platform's rendered tree, which is why the review manifest and the memory store both live under .agentic-toolkit/ and not under .agents/.
anchors:
  - path: .gitignore
    blob: 8417fc12fc7b
  - path: source/toolkit/internal/review/manifest.go
    blob: 2f0b77375bc8
  - path: source/toolkit/internal/memory/types.go
    blob: 52b40ea9475f
confidence: verified
---

A Platform adapter's output directory is regenerated and pruned by `agtk render`
(see [[render-prunes-manifest-files-it-no-longer-owns]]), so a repo ignores it
wholesale — `.gitignore:17-22` lists one blanket rule per rendered root
(`/.claude/`, `/CLAUDE.md`, `/.mcp.json`, `/.codex/`, `/AGENTS.md`, `/.agents/`).
Anything committed and hand-maintained placed inside one of those trees is
reachable by the ignore rule that covers it, and the only alternatives are an
enumerated (leaky) ignore rule or moving the content out. Both trees that once
sat under `.agents/` were moved out:

- The review manifest: `ManifestDir = ".agentic-toolkit/code-review"`
  (`source/toolkit/internal/review/manifest.go:16`), with the reason in its doc
  comment (`:9-15`). `LegacyManifestDir = ".agents/code-review"` (`:25`) is kept
  because the two loaders differ: `Load` refuses a manifest found there on disk,
  while `LoadAtRef` reads it, since `git mv` cannot reach history — see
  [[a-manifest-missing-at-the-ref-falls-back-silently]].
- The memory store: `DefaultRoot = ".agentic-toolkit/memory"`
  (`source/toolkit/internal/memory/types.go:34`), with the same reasoning in the
  const's doc comment (`:25-33`): the rule "binds this default as much as a path a
  consumer picks, because a consumer that sets nothing gets this one".

The store has no legacy detection: a store left at `.memory/` or `.agents/memory/`
reads as an empty one (`docs/CONSUMER-GUIDE.md:584-586`). Setting `memory.root` is
entry-manifest-only, see [[memory-config-is-entry-manifest-only]].
