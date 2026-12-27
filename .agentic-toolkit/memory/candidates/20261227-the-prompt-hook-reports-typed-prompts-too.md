---
about: "the prompt-submit hook reports every prompt and not only wake-ups, because the collector keeps the first report of a prompt id"
saw:
  - source/toolkit/internal/cli/session_prompt.go
  - source/toolkit/internal/collector/labels.go
  - docs/adr/0070-the-collector-relabels-rows-the-harness-left-without-their-skill.md
---

A typed prompt is reported with an empty `tool_use_id` (`promptReportOf`, `cli/session_prompt.go`). `reportPrompt`
(`collector/labels.go`) takes the first report of a prompt id as final. Reporting wake-ups alone leaves the typed prompt
unknown, so background work that finishes while it runs can be taken for its cause (ADR 0070).
