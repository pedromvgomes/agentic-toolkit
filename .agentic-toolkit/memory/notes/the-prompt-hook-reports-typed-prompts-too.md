---
name: the-prompt-hook-reports-typed-prompts-too
kind: rationale
description: The prompt-submit hook reports every prompt, not only wake-ups, because the collector keeps the first report of a prompt id.
anchors:
  - path: source/toolkit/internal/cli/session_prompt.go
    blob: 283ffd3daa56
  - path: source/toolkit/internal/collector/labels.go
    blob: 43ef1862fb29
  - path: docs/adr/0070-the-collector-relabels-rows-the-harness-left-without-their-skill.md
    blob: 564c45f00e32
confidence: verified
---

A typed prompt is reported with an empty `tool_use_id` (`promptReportOf` and `wakingToolUse`,
`source/toolkit/internal/cli/session_prompt.go:85-103`). `reportPrompt`
(`source/toolkit/internal/collector/labels.go:192-199`) takes the first report of a prompt id as final.
Reporting wake-ups alone would leave a typed prompt unknown, so background work finishing while it runs
could be taken for its cause (ADR 0070).
