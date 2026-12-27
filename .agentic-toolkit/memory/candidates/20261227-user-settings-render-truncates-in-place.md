---
about: "Claude Code's user settings.json has two agtk writers, and the render's is not atomic"
saw:
  - source/toolkit/internal/adapters/claude/settings.go
  - source/toolkit/internal/monitor/telemetry.go
---

A user-scope render writes `~/.claude/settings.json` with `os.WriteFile`
(`writeSettings`, source/toolkit/internal/adapters/claude/settings.go), which truncates before it
writes, so a concurrent reader can see zero bytes. `agtk monitor init` writes the same file, so
`replaceFile` (source/toolkit/internal/monitor/telemetry.go) re-reads it just before the rename and
fails when it differs from what was first read; without that a blank read replaces every setting.

The render also deletes each key listed in `_meta.agtk.managed` whole. When `env` is listed, the next
`agtk render --scope user` drops the variables init wrote; `rendersEnv` in telemetry.go makes init
say so.
