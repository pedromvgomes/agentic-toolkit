---
about: "The internal/cli/tests package re-execs its own test binary as agtk, so contract tests observe the real entry point's exit codes, stdout and stderr"
saw:
  - source/toolkit/internal/cli/tests/binary_test.go
  - source/toolkit/internal/cli/tests/command_surface_test.go
  - source/toolkit/internal/cli/tests/testdata/command-surface.txt
---

`TestMain` in `binary_test.go` runs `cli.Execute()` when `AGTK_CLI_TESTS_ACT_AS_AGTK=1`, and `runBinaryIn` builds the child's environment from `PATH` alone plus a temporary `HOME`/`XDG_*`, so a developer's config or token never changes a result. `testdata/command-surface.txt` is the golden of every command path and flag; `TestTheCommandTreeIsExactlyTheGolden` walks `agtk __complete` and fails on any command the golden lacks. `usageErrorExit` in `binary_test.go` is the one constant a change to the usage-error exit code edits. Any other `TestMain` added to this package would take the binary mode away.
