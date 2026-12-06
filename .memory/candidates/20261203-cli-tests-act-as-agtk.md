---
about: "The internal/cli/tests package re-execs its own test binary as agtk, so contract tests observe the real entry point's exit codes, stdout and stderr"
saw:
  - source/toolkit/internal/cli/tests/binary_test.go
  - source/toolkit/internal/cli/tests/command_surface_test.go
  - source/toolkit/internal/cli/tests/testdata/command-surface.txt
  - source/toolkit/internal/cli/tests/update_config_test.go
---

`TestMain` in `binary_test.go:19-24` runs `cli.Execute()` when `AGTK_CLI_TESTS_ACT_AS_AGTK=1`, and
`runBinaryIn` builds the child's environment from `PATH` alone plus a temporary `HOME`/`XDG_*`
(`GIT_CONFIG_NOSYSTEM`, `GIT_TERMINAL_PROMPT=0` too), so a developer's config or token never changes a
result. `testdata/command-surface.txt` is the golden of every command path and flag;
`TestTheCommandTreeIsExactlyTheGolden` (`command_surface_test.go:62`) walks `agtk __complete` (the
library's completion, `WithCompletion` in `cli/app.go`) and fails on any command the golden lacks.
`usageErrorExit = 2` in `binary_test.go` is the one constant a change to the usage-error exit code
edits (ADR 0036). Any other `TestMain` added to this package would take the binary mode away.

Tests that need a seam the process cannot give (a fake release source, a terminal, a state dir) go
in-process instead: `cli.Options{Env, Update}` into `cli.ExecuteApp`/`NewApp`
(`cli/app.go:21-31`, `:148`), as `update_config_test.go` does with `releasedAs`. The binary mode
cannot inject an `update.Config`.
