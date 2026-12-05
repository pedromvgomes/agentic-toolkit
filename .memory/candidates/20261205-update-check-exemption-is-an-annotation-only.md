---
about: "The background update check is skipped by spec.SkipUpdateCheck on a command; no leaf-name match for update remains"
saw:
  - source/toolkit/internal/cli/app.go
  - source/toolkit/internal/cli/cloud.go
  - source/toolkit/internal/cli/guard.go
  - source/toolkit/internal/cli/tests/update_config_test.go
targets: update-check-exemption-keys-off-an-annotation
verdict: now-false
---
Half-true: the annotation idea survives, the mechanism and pointers do not. `annotationSkipUpdateCheck`,
`cmd.Name() == "update"` and the `Env.StartUpdateCheck` seam are gone. Exemption is `spec.SkipUpdateCheck`
in a command's `Annotations`, set on `cloud init` (`cli/cloud.go:58-61`) and `guard footers`
(`cli/guard.go:50-56`) and honoured by the update library's hooks wired in `updateCheckHooks`
(`cli/app.go:67-95`). The `update` command is provided by `updatecmd.Commands`, so the leaf-name
gotcha ("any future subcommand named update skips the check") no longer exists in agtk. Test is now
`TestTheBackgroundCheckSkipsCloudInitAndRunsAroundInit` (`cli/tests/update_config_test.go:171`), which
observes a counting release source through `cli.Options.Update` rather than a seam on Env. Not
checked: whether the library itself exempts its own `update` command (the test does not cover it).
