---
name: hook-fail-closed-is-never-rendered
kind: gotcha
description: A hook's fail_closed parses and validates but no adapter ever writes it, so every rendered hook is fail-open on every platform.
anchors:
  - path: source/toolkit/internal/definitions/types.go
    blob: 648f893ea045
  - path: docs/SCHEMA.md
    blob: 184399139b7f
  - path: source/toolkit/internal/adapters/*/*.go
    matches:
      - path: source/toolkit/internal/adapters/claude/diff.go
        blob: 345898ec48ad
      - path: source/toolkit/internal/adapters/claude/ephemeral_internal_test.go
        blob: 150eef6edd04
      - path: source/toolkit/internal/adapters/claude/files.go
        blob: 5b1a1fdd0787
      - path: source/toolkit/internal/adapters/claude/instructions.go
        blob: c9055e9ff7b4
      - path: source/toolkit/internal/adapters/claude/mcp.go
        blob: 44eaacda0b24
      - path: source/toolkit/internal/adapters/claude/render.go
        blob: 9db7a849ccb8
      - path: source/toolkit/internal/adapters/claude/settings.go
        blob: 26b483dfb930
      - path: source/toolkit/internal/adapters/codex/agent.go
        blob: 78232a294a5c
      - path: source/toolkit/internal/adapters/codex/agentsmd.go
        blob: f8538fe791a1
      - path: source/toolkit/internal/adapters/codex/command.go
        blob: d0aff05bb974
      - path: source/toolkit/internal/adapters/codex/config.go
        blob: cd1b1d31f9a4
      - path: source/toolkit/internal/adapters/codex/diff.go
        blob: 04fb3b475a70
      - path: source/toolkit/internal/adapters/codex/ephemeral_internal_test.go
        blob: a9b348f0f130
      - path: source/toolkit/internal/adapters/codex/files.go
        blob: 4b74d0a0f257
      - path: source/toolkit/internal/adapters/codex/mcp.go
        blob: 46005bfed344
      - path: source/toolkit/internal/adapters/codex/render.go
        blob: d7a33fb76428
      - path: source/toolkit/internal/adapters/fsops/drift.go
        blob: 355cefe26ea8
      - path: source/toolkit/internal/adapters/fsops/fsops.go
        blob: d07cddc19ada
      - path: source/toolkit/internal/adapters/fsops/preflight.go
        blob: dbbb168d4605
confidence: verified
---

`Hook.FailClosed` is declared at `source/toolkit/internal/definitions/types.go:314`
(`yaml:"fail_closed,omitempty"`) and documented at `docs/SCHEMA.md:261` — "If true, a
non-zero exit blocks the action; default is fail-open."

No adapter renders it:

- **Claude.** `collectHooks` (`source/toolkit/internal/adapters/claude/settings.go:239`) is the
  only place a `Hook` becomes a Claude `hooks` entry, and it reads `h.Event`, `h.Matcher`,
  `h.Handler.{Type,Command,Prompt,Model}` and `h.Timeout` — never `h.FailClosed`.
  The drop is silent: nothing is reported.
- **Codex.** `collectHooks` (`source/toolkit/internal/adapters/codex/config.go:382`) drops it
  deliberately, and says so at `config.go:379-381`: a Codex hook blocks by what it exits with, not by
  a key in the config. Documented at `docs/CONSUMER-GUIDE.md:471` and
  `docs/adr/0015-a-stack-opts-into-a-platform-and-every-category-lands.md:87`.

So `fail_closed: true` parses cleanly, validates, and silently does nothing: the platform's own
fail-open default governs. A hook that must block on failure has to encode that in the
command itself, not in this field.

Quick check: `grep -rn FailClosed source/toolkit/internal/adapters` returns only the Codex comment.
The glob anchor spans every adapter directory because the claim is that no file in any adapter
writes this field, which a new adapter would falsify.
