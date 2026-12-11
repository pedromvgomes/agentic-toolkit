---
name: nonzero-exit-needs-a-sentinel-in-execute
kind: invariant
description: A command that prints its own report and exits non-zero must return spec.Coded(1, spec.Reported(err)); a plain error prints a second line from the library beside the report.
anchors:
  - path: source/toolkit/internal/cli/status.go
    blob: 00f9fed7022e
  - path: source/toolkit/internal/cli/memory.go
    blob: 3f5619e9fbce
  - path: source/toolkit/internal/cli/cloud.go
    blob: 12b45c4d326f
  - path: source/toolkit/internal/cli/prwait.go
    blob: 832318e314ae
  - path: source/toolkit/internal/cli/guard.go
    blob: 896b7665810c
confidence: suspect
---

`Execute` is now a one-liner (`cli/root.go:103`) with no sentinel branches or `renderTopLevelError`. The protocol moved to
the command: after printing, return `spec.Coded(code, spec.Reported(err))`, where `Reported` suppresses the library's
error line and `Coded` sets the exit. Sites per the explorer's re-check: status drift (`cli/status.go:50`), memory
sentinels via `reportedMemoryErr` (`cli/memory.go:70-79`: stale, lint, curate, unfolded) wired by `memorySpecRun`, cloud
init (`cli/cloud.go:66`), `pr wait` via `codedExit` (`cli/prwait.go:38-47`), `guard footers` (`cli/guard.go:60-63`).
Forgetting it prints a second error line beside the report. The scope is unchanged: a rendered hook's exit is the
platform's, see [[hook-fail-closed-is-never-rendered]]; `update --check` exit 10 is the library's. Line numbers were not
re-read when curating. See [[agtk-exit-codes-and-help-stream-are-read-by-hooks-and-skills]].
