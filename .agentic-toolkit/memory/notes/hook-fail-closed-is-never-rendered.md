---
name: hook-fail-closed-is-never-rendered
kind: gotcha
description: A hook's fail_closed parses and validates but no adapter ever writes it, so every rendered hook is fail-open on every platform.
anchors:
  - path: source/toolkit/internal/definitions/types.go
    blob: b9ae47818350
  - path: docs/SCHEMA.md
    blob: 58f205331e07
  - path: source/toolkit/internal/adapters/*/*.go
    matches:
      - path: source/toolkit/internal/adapters/claude/diff.go
        blob: 2c005d3f85ae
      - path: source/toolkit/internal/adapters/claude/ephemeral_internal_test.go
        blob: 150eef6edd04
      - path: source/toolkit/internal/adapters/claude/files.go
        blob: d7d197676866
      - path: source/toolkit/internal/adapters/claude/instructions.go
        blob: 0eacdb683976
      - path: source/toolkit/internal/adapters/claude/mcp.go
        blob: 69ecb724a03f
      - path: source/toolkit/internal/adapters/claude/render.go
        blob: 2d8567878d6d
      - path: source/toolkit/internal/adapters/claude/settings.go
        blob: c5a0bf32cef5
      - path: source/toolkit/internal/adapters/codex/agent.go
        blob: 9e16b6f60b26
      - path: source/toolkit/internal/adapters/codex/agentsmd.go
        blob: d2e1abfc1661
      - path: source/toolkit/internal/adapters/codex/command.go
        blob: ce675e322186
      - path: source/toolkit/internal/adapters/codex/config.go
        blob: 26605d0b0b16
      - path: source/toolkit/internal/adapters/codex/diff.go
        blob: 04c7c964915a
      - path: source/toolkit/internal/adapters/codex/ephemeral_internal_test.go
        blob: a9b348f0f130
      - path: source/toolkit/internal/adapters/codex/files.go
        blob: ace5afbc2fb6
      - path: source/toolkit/internal/adapters/codex/render.go
        blob: f24e95c11a68
      - path: source/toolkit/internal/adapters/fsops/fsops.go
        blob: c77aebbe5190
confidence: verified
---

`Hook.FailClosed` is declared at `source/toolkit/internal/definitions/types.go:312`
(`yaml:"fail_closed,omitempty"`) and documented at `docs/SCHEMA.md:260` — "If true, a
non-zero exit blocks the action; default is fail-open."

No adapter renders it:

- **Claude.** `collectHooks` (`source/toolkit/internal/adapters/claude/settings.go:229`) is the
  only place a `Hook` becomes a Claude `hooks` entry, and it reads `h.Event`, `h.Matcher`,
  `h.Handler.{Type,Command,Prompt,Model}` and `h.Timeout` — never `h.FailClosed`.
  The drop is silent: nothing is reported.
- **Codex.** `collectHooks` (`source/toolkit/internal/adapters/codex/config.go:383`) drops it
  deliberately, and says so at `config.go:380-382`: a Codex hook blocks by what it exits with, not by
  a key in the config. Documented at `docs/CONSUMER-GUIDE.md:388` and
  `docs/adr/0015-a-stack-opts-into-a-platform-and-every-category-lands.md:87`.

So `fail_closed: true` parses cleanly, validates, and silently does nothing: the platform's own
fail-open default governs. A hook that must block on failure has to encode that in the
command itself, not in this field.

Quick check: `grep -rn FailClosed source/toolkit/internal/adapters` returns only the Codex comment.
The glob anchor spans every adapter directory because the claim is that no file in any adapter
writes this field, which a new adapter would falsify.
