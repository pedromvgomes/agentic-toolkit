---
name: nonzero-exit-needs-a-sentinel-in-execute
kind: invariant
description: A command that prints its own report and exits non-zero must return spec.Coded(code, spec.Reported(err)); a plain error prints a second line from the library beside the report.
anchors:
  - path: source/toolkit/internal/cli/status.go
    blob: 1d6ca937807a
  - path: source/toolkit/internal/cli/memory.go
    blob: 3f9810d193c3
  - path: source/toolkit/internal/cli/cloud.go
    blob: 12b45c4d326f
  - path: source/toolkit/internal/cli/prwait.go
    blob: 832318e314ae
  - path: source/toolkit/internal/cli/guard.go
    blob: 896b7665810c
  - path: source/toolkit/internal/cli/codereview_loop.go
    blob: 65f5edcc21d4
confidence: verified
---

`Execute` is a one-liner (`cli/root.go:106`) with no sentinel branches. The protocol lives in the command: after
printing, return `spec.Coded(code, spec.Reported(err))`, where `Reported` suppresses the library's error line and `Coded`
sets the exit. Sites: status drift (`cli/status.go:60`), the memory sentinels via `reportedMemoryErr`
(`cli/memory.go:73-80`: stale, lint, curate, unfolded) wired by `memorySpecRun` (`:60`), cloud init (`cli/cloud.go:66`),
`pr wait` via `codedExit` (`cli/prwait.go:44`), `guard footers` (`cli/guard.go:61-63`) and the review loop's ledger status
(`cli/codereview_loop.go:111`, `cli/codereview_loop_run.go:116`). A new memory sentinel must also be added to the list in
`reportedMemoryErr`. Forgetting any of this prints a second error line beside the report.

A rendered hook's exit is the platform's, see [[hook-fail-closed-is-never-rendered]].
See [[agtk-exit-codes-and-help-stream-are-read-by-hooks-and-skills]].
