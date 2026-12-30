---
name: nonzero-exit-needs-a-sentinel-in-execute
kind: invariant
description: A command that prints its own report and exits non-zero must return spec.Coded(code, spec.Reported(err)); a plain error prints a second line from the library beside the report.
anchors:
  - path: source/toolkit/internal/cli/status.go
    blob: f0be424a664b
  - path: source/toolkit/internal/cli/memory.go
    blob: d00be14f3de8
  - path: source/toolkit/internal/cli/cloud.go
    blob: 12b45c4d326f
  - path: source/toolkit/internal/cli/prwait.go
    blob: 818751d5c782
  - path: source/toolkit/internal/cli/guard.go
    blob: 13637e196db9
  - path: source/toolkit/internal/cli/codereview_loop.go
    blob: f0f7bf08fe02
confidence: verified
---

`Execute` is a one-liner (`cli/root.go:106`) with no sentinel branches. The protocol lives in the command: after
printing, return `spec.Coded(code, spec.Reported(err))`, where `Reported` suppresses the library's error line and `Coded`
sets the exit. Sites: status drift (`cli/status.go:67`), the memory sentinels via `reportedMemoryErr`
(`cli/memory.go:73-80`: stale, lint, curate, unfolded) wired by `memorySpecRun` (`:60`), cloud init (`cli/cloud.go:66`),
`pr wait` via `codedExit` (`cli/prwait.go:46`), `guard footers` (`cli/guard.go:61-63`) and the review loop's ledger status
(`cli/codereview_loop.go:115`, `cli/codereview_loop_run.go:136`). A new memory sentinel must also be added to the list in
`reportedMemoryErr`. Forgetting any of this prints a second error line beside the report.

A rendered hook's exit is the platform's, see [[hook-fail-closed-is-never-rendered]].
See [[agtk-exit-codes-and-help-stream-are-read-by-hooks-and-skills]].
