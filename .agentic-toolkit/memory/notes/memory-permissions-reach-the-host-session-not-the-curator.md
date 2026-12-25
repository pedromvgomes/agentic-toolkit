---
name: memory-permissions-reach-the-host-session-not-the-curator
kind: gotcha
description: memory-permissions.yaml and the adapter's store-path grants apply to the host session and explorer only; the headless curator runs with --setting-sources empty and takes its grants from argv.
anchors:
  - path: .agentic-toolkit/catalog/settings/memory-permissions.yaml
    blob: 0a687f250bde
  - path: source/toolkit/internal/adapters/claude/settings.go
    blob: c5a0bf32cef5
  - path: source/toolkit/internal/curator/curator.go
    blob: 36f18e76803b
  - path: docs/adr/0004-the-curator-ships-in-the-binary.md
    blob: 123f8eae6042
  - path: docs/CONSUMER-GUIDE.md
    blob: 87e7b7d1d3a5
confidence: verified
---

- `agtk memory curate` runs `claude -p` with `--setting-sources ""` (ADR 0004,
  `docs/adr/0004-the-curator-ships-in-the-binary.md:11-16`), so a consumer's rendered
  `.claude/settings.json` is out of its reach. Its authority is the argv `--allowedTools` from
  `allowedTools` (`curator.go:318-381`). Adding `Bash(git rm ...)` to `memory-permissions.yaml`
  changes what the explorer/main session may run unprompted, not what the curator may do.
- A store-path literal cannot go in the definition: path grants depend on `memory.root`, which only
  the entry manifest sets (`memory-permissions.yaml:13-19`). The adapter appends them:
  `addMemoryGrants` (`adapters/claude/settings.go:299`) and `memoryGrants` (`:399`), giving
  `Read(**/<root>/INDEX.md)` and `Edit(**/<root>/candidates/**)` (`:407-410`), only in project scope,
  when `usesMemoryStore` (`:371`) holds and some definition already contributes `permissions.allow`
  (a deny-only contribution gets none). A delete grant for candidates would belong there.
- The explorer's `Edit(**/<root>/candidates/**)` covers Write/Edit, not deletion; the curator's
  deletion is the argv `Bash(rm <candidatesDir>/*)` (`curator.go:369-371`).
- The render tests are membership checks (`hasRule`, `cli/tests/memory_stack_render_test.go`), so
  adding a grant breaks none; a new want must be added by hand. Adapter tests:
  `adapters/claude/tests/memory_grants_test.go`.
- Docs: `docs/CONSUMER-GUIDE.md:588-593`, and the `permissions` merge section at `:246`.
See also [[new-memory-subcommand-touchpoints]].
