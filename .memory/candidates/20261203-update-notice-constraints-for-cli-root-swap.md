---
about: "How the vipengele App wires config and the background update check: config loads before every command except SkipConfig and a bad one exits 1; the check skips SkipUpdateCheck commands; guard footers skips both; the config dir name is shared with the GitHub App registration"
saw:
  - source/toolkit/internal/cli/app.go
  - source/toolkit/internal/cli/guard.go
  - source/toolkit/internal/cli/cloud.go
  - source/toolkit/internal/config/config.go
  - source/toolkit/internal/githubapp/credential.go
  - source/toolkit/internal/selfupdate/selfupdate.go
  - source/toolkit/internal/cli/tests/update_config_test.go
---
- Config: `vcli.WithConfig(config.Default())` (`cli/app.go:48`) loads `config.yaml` before every command
  except those annotated `spec.SkipConfig`; a file that does not load stops the command with exit 1,
  naming key and line (`app.go:30-35`, `TestABrokenConfigStopsACommandNamingTheKeyAndItsLine`
  `update_config_test.go:91`). `config.Validate` rejects `check_interval` under 1h
  (`config/config.go`; `TestACheckIntervalUnderAnHourStopsACommandNamingTheKey`, `update_config_test.go:107`).
- `SkipConfig` + `SkipUpdateCheck` are set on `guard footers` (`cli/guard.go:50-56`) and `cloud init`
  (`cli/cloud.go:58-61`). A broken config therefore cannot stop the footer guard (a stop would be exit 1
  on a command that must block; it exits 2 anyway) and neither command touches the network
  (`TestCommandsThatSkipTheConfigRunUnderABrokenConfig` `:116`,
  `TestTheBackgroundCheckSkipsCloudInitAndRunsAroundInit` `:171`). Exemption is by annotation only; no
  leaf-name match exists.
- The check: pre/post hooks built by `updateCheckHooks` (`app.go:67-95`); per run the user's
  `auto_update` preferences are applied with `selfupdate.ApplyAutoUpdate` (enabled false disables the
  check, `selfupdate.go:67-70`; `TestDisablingAutoUpdateStartsNoBackgroundCheck` `:192`). The hooks
  never fail a command. Gates on terminal, dev build, throttle and the time budget now live in the update
  library, not in agtk: not re-read here.
- `removeRetiredUpdateState` (`app.go:112-123`) is a pre-run that deletes the old `state.yaml` and returns
  nil on every path, because a pre-run error stops the command and on `guard footers` that would let a
  commit through unchecked. Any hook added to the App must keep that property.
- Config dir is shared: `githubapp.Dir()` resolves `paths.Config` for `identity.Agtk()` (DirName
  `agentic-toolkit`) in the XDG layout on every OS (`githubapp/credential.go:62-71`); the App uses the
  same layout, `TestTheRegistrationDirectoryIsAgtksConfigDirectory` (`update_config_test.go:217`) pins that
  both give `$XDG_CONFIG_HOME/agentic-toolkit` or `~/.config/agentic-toolkit`. Changing `DirName` or
  the layout orphans registered Apps.
