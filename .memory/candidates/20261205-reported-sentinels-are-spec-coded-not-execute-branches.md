---
about: "A command that already printed its report returns spec.Coded(1, spec.Reported(err)); Execute and its sentinel branches no longer exist"
saw:
  - source/toolkit/internal/cli/memory.go
  - source/toolkit/internal/cli/status.go
  - source/toolkit/internal/cli/cloud.go
  - source/toolkit/internal/cli/prwait.go
  - source/toolkit/internal/cli/guard.go
targets: nonzero-exit-needs-a-sentinel-in-execute
verdict: now-false
---
`Execute` is a one-liner (`cli/root.go:103`) and has no sentinel branches or `renderTopLevelError`. The
protocol is now at the command: after printing, return `spec.Coded(code, spec.Reported(err))`, where
`Reported` suppresses the library's error line and `Coded` sets the exit. Sites: status drift
`cli/status.go:50`, memory sentinels via `reportedMemoryErr` `cli/memory.go:70-79` (stale, lint,
curate, unfolded) wired by `memorySpecRun`, cloud init `cli/cloud.go:66`, `pr wait` via `codedExit`
`cli/prwait.go:38-47`, `guard footers` `cli/guard.go:60-63`. Failure mode if forgotten: a plain error
prints a second line (the library's error rendering) beside the report. The scope paragraph (a rendered
hook's exit is the platform's, see hook-fail-closed-is-never-rendered) is unchanged. `update --check`
exit 10 is the library's, not an agtk sentinel.
