---
name: cli-tests-act-as-agtk
kind: gotcha
description: The internal/cli/tests package re-execs its own test binary as agtk, so it can have only one TestMain, and seams the process cannot give (fake release source, terminal) need in-process tests.
anchors:
  - path: source/toolkit/internal/cli/tests/binary_test.go
    blob: edda27b46b65
  - path: source/toolkit/internal/cli/tests/command_surface_test.go
    blob: 013775010a07
  - path: source/toolkit/internal/cli/tests/testdata/command-surface.txt
    blob: 0251e295f410
  - path: source/toolkit/internal/cli/tests/update_config_test.go
    blob: fc4bd791199e
confidence: verified
---

`TestMain` in `binary_test.go:26-31` runs `cli.Execute()` when `AGTK_CLI_TESTS_ACT_AS_AGTK=1`, or when the arguments are
exactly `monitor run` (`monitor start` spawns the binary without that variable), so contract tests observe
the real entry point's exit code, stdout and stderr. `runBinaryIn` builds the child's environment from `PATH` alone plus
a temporary `HOME`/`XDG_*` (`GIT_CONFIG_NOSYSTEM`, `GIT_TERMINAL_PROMPT=0` too), so a developer's config or token never
changes a result. `testdata/command-surface.txt` is the golden of every command path and flag;
`TestTheCommandTreeIsExactlyTheGolden` (`command_surface_test.go:62`) fails on any command the golden lacks.
`usageErrorExit = 2` (`binary_test.go:37`) is the one constant a change to the usage-error exit code edits (ADR 0036).
Any other `TestMain` added to this package would take the binary mode away.

Tests that need a seam the process cannot give (a fake release source, a terminal, a state dir) go in-process instead:
`cli.Options{Env, Update}` into `cli.ExecuteApp`/`NewApp`, as `update_config_test.go` does with `releasedAs`. The binary
mode cannot inject an `update.Config`.
