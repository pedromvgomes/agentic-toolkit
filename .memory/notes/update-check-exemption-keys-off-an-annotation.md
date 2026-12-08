---
name: update-check-exemption-keys-off-an-annotation
kind: gotcha
description: Config loading and the background update check are skipped per command by the spec.SkipConfig and spec.SkipUpdateCheck annotations (guard footers, cloud init), never by command name, and a pre-run hook must never return an error.
anchors:
  - path: source/toolkit/internal/cli/app.go
    blob: 83a9a0f01176
  - path: source/toolkit/internal/cli/cloud.go
    blob: 12b45c4d326f
  - path: source/toolkit/internal/cli/guard.go
    blob: 896b7665810c
  - path: source/toolkit/internal/cli/tests/update_config_test.go
    blob: d8084bc8b708
confidence: verified
---

`vcli.WithConfig(config.Default())` (`cli/app.go:54`) loads `config.yaml` before every command not annotated
`spec.SkipConfig`; a file that does not load stops the command with exit 1 naming key and line
(`TestABrokenConfigStopsACommandNamingTheKeyAndItsLine`, `update_config_test.go:91`; unknown keys are rejected).
`config.Validate` rejects a `check_interval` under 1h. `SkipConfig` and `SkipUpdateCheck` are both set on `guard footers`
(`cli/guard.go:55-56`) and `cloud init` (`cli/cloud.go:60-61`): a broken config cannot stop the footer guard (it must
block, and exits 2 anyway), and neither touches the network (`TestCommandsThatSkipTheConfigRunUnderABrokenConfig`,
`TestTheBackgroundCheckSkipsCloudInitAndRunsAroundInit`, `:116`, `:171`). Exemption is by annotation only; the `update`
command comes from the library, so no leaf-name match exists in agtk (the old gotcha that any subcommand named `update`
or `init` was exempt is gone).

The check runs through hooks from `updateCheckHooks` (`app.go:75`), which never fail a command.
`removeRetiredUpdateState` (`app.go:111`) is a pre-run that deletes the old `state.yaml` and returns nil on every
path: a pre-run error stops the command, and on `guard footers` that would let a commit through unchecked. Any hook
added to the App must keep that property. Not re-read: whether the library exempts its own `update` command from the
check. Related: [[auto-update-config-does-not-gate-agtk-update]].
