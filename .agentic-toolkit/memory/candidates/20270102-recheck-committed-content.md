---
about: "committed content still lives outside the rendered trees"
saw:
  - .gitignore
  - source/toolkit/internal/review/manifest.go
targets: committed-content-cannot-live-in-a-rendered-tree
verdict: still-true
---

`.gitignore` still holds the blanket `/.claude/`, `/CLAUDE.md`, `/.mcp.json`, `/.codex/`,
`/AGENTS.md`, `/.agents/` rules; `ManifestDir` is `.agentic-toolkit/code-review`
(`review/manifest.go:16`). Only the `.gitignore` line numbers may differ.
