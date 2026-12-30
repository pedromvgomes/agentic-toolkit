---
name: user-settings-render-truncates-in-place
kind: gotcha
description: ~/.claude/settings.json has two agtk writers; the render's write is not atomic, and it deletes whole each key it manages, env included.
anchors:
  - path: source/toolkit/internal/adapters/claude/settings.go
    blob: 26b483dfb930
  - path: source/toolkit/internal/monitor/telemetry.go
    blob: 325c500658f2
confidence: verified
---

A user-scope render writes settings with `os.WriteFile`
(`source/toolkit/internal/adapters/claude/settings.go:171`), which truncates before writing, so a
concurrent reader can see zero bytes. `agtk monitor init` writes the same file, so `replaceFile`
(`source/toolkit/internal/monitor/telemetry.go:417`) re-reads it before the rename and fails when it
differs from what was first read; without that a blank read would replace every setting.

The render also drops each key listed in `_meta.agtk.managed` whole (`settings.go:75`). When `env` is
listed, the next user-scope render drops the variables init wrote; `rendersEnv` (`telemetry.go:309-314`)
detects that so init can say so.
