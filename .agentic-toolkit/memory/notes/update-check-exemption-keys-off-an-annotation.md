---
name: update-check-exemption-keys-off-an-annotation
kind: gotcha
description: Config loading and the background update check are skipped per command by the spec.SkipConfig and spec.SkipUpdateCheck annotations (guard footers, cloud init, usage login/logout, monitor), never by command name, and a pre-run hook must never return an error.
anchors:
  - path: source/toolkit/internal/cli/app.go
    blob: 3ec3773901b9
  - path: source/toolkit/internal/cli/cloud.go
    blob: 12b45c4d326f
  - path: source/toolkit/internal/cli/guard.go
    blob: 896b7665810c
  - path: source/toolkit/internal/cli/usage_login.go
    blob: 62622f2126be
  - path: source/toolkit/internal/cli/monitor.go
    blob: 254167038dc8
  - path: source/toolkit/internal/cli/tests/update_config_test.go
    blob: fc4bd791199e
confidence: verified
---

`vcli.WithConfig(config.Default())` (`cli/app.go:54`) loads `config.yaml` before every command not annotated
`spec.SkipConfig`; a file that does not load stops the command with exit 1 naming key and line
(`TestABrokenConfigStopsACommandNamingTheKeyAndItsLine`, `update_config_test.go:90`). `config.Validate` rejects a
`check_interval` under 1h.

Both annotations are set on `guard footers` (`cli/guard.go:55-56`), `cloud init` (`cli/cloud.go:60-61`) and `usage
login`/`logout` (`cli/usage_login.go:94-95`, `:219-220`); the `monitor` commands set only `SkipUpdateCheck`
(`cli/monitor.go:96`, `:123`, `:147`), so a broken config still stops them. A broken config cannot stop the footer guard
(it must block, and exits 2 anyway). Tests: `TestCommandsThatSkipTheConfigRunUnderABrokenConfig` (`:115`),
`TestTheBackgroundCheckSkipsCloudInitAndRunsAroundInit` (`:170`). Exemption is by annotation only; no name match exists.

The check runs through hooks from `updateCheckHooks` (`app.go:75`), which never fail a command.
`removeRetiredUpdateState` (`app.go:111`) is a pre-run that deletes the old `state.yaml` and returns nil on every
path: a pre-run error stops the command, and on `guard footers` that would let a commit through unchecked. Any hook
added to the App must keep that property. Not re-read: whether the library exempts its own `update` command from the
check. Related: [[auto-update-config-does-not-gate-agtk-update]].
