---
about: "A user config.yaml that does not load now stops the command with exit 1 naming key and line; the swallowed-error behaviour and the userconfig package are gone"
saw:
  - source/toolkit/internal/cli/app.go
  - source/toolkit/internal/config/config.go
  - source/toolkit/internal/cli/tests/update_config_test.go
targets: user-config-errors-are-swallowed-by-root
verdict: now-false
---
`internal/userconfig` and `startBackgroundCheck` no longer exist. Config loads through
`vcli.WithConfig(config.Default())` (`cli/app.go:48`) before every command not annotated
`spec.SkipConfig`, and a load error aborts that command with exit 1 naming the key and line
(`app.go` doc on `NewApp`; `TestABrokenConfigStopsACommandNamingTheKeyAndItsLine`,
`cli/tests/update_config_test.go:91`; unknown keys are rejected, the `config` package doc
`config/config.go:1-12`). Commands annotated `SkipConfig` (`guard footers`, `cloud init`) run under a
broken config (`:116`). An empty or comment-only file yields defaults. The doc/behaviour mismatch the
note described is closed. Retire the note.
