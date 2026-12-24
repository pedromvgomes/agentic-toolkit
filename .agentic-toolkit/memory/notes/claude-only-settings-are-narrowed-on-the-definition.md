---
name: claude-only-settings-are-narrowed-on-the-definition
kind: gotcha
description: "A settings key only Claude Code understands must carry platforms: [claude] on its definition; a stack cannot narrow it, and omitting it writes a stray table into codex config.toml."
anchors:
  - path: .agentic-toolkit/catalog/settings/no-attribution.yaml
    blob: 1ad9b296f12a
  - path: source/toolkit/internal/stack/parser.go
    blob: b149c88e71d1
  - path: source/toolkit/internal/adapters/codex/config.go
    blob: 26605d0b0b16
  - path: source/toolkit/internal/cli/tests/no_attribution_stack_render_test.go
    blob: 82bc747223df
confidence: verified
---

The codex adapter merges every settings definition targeting it into `.codex/config.toml`
(`adapters/codex/config.go`) and does not know which keys are Claude vocabulary; the only thing
keeping one out is the definition's own `platforms: [claude]`
(`.agentic-toolkit/catalog/settings/no-attribution.yaml:3`, reason at `:10-11`).

It cannot be narrowed at the stack: `detectRepoOnlyFields` (`stack/parser.go:531`) rejects
`platforms:` in a stack file as a repo property (`repoOnlyTopLevelKeys`, `:541`), since it belongs
to the entry manifest.

Testing needs a second contributor: the no-attribution stack alone writes nothing to codex, so
asserting `attribution` is absent from a file never written proves nothing.
`TestTheNoAttributionStacksSettingDoesNotReachCodex` (`no_attribution_stack_render_test.go:30`)
stages a shared stack with `model: gpt-5-codex` (`:98`), asserts it reached `config.toml`, then
asserts `attribution` is absent.
