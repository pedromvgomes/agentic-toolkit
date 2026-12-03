---
about: "Constraints a replacement CLI root must keep: background update check is gated by tty, dev version and userconfig, runs with a 2s budget, is exempt only for update and cloud init, and guard footers survives only because userconfig errors are swallowed"
saw:
  - source/toolkit/internal/cli/root.go
  - source/toolkit/internal/updatecheck/checker.go
  - source/toolkit/internal/updatecheck/throttle.go
  - source/toolkit/internal/userconfig/loader.go
  - source/toolkit/internal/githubapp/credential.go
  - source/toolkit/internal/cli/guard.go
---
Found while scoping a move of root/updatecheck/updatestate/userconfig/version/updater onto vipengele libraries.

- Check starts in PersistentPreRunE (`root.go:173`) unless `cmd.Name()=="update"` or annotation `agtk.skip-update-check` (`root.go:103`); `cloud init` sets it. Drain is non-blocking in PersistentPostRunE (`root.go:178-181`, `drainBackgroundCheck`), prints one stderr line, drops a result not yet arrived.
- Gates in `startBackgroundCheck` (`root.go:199-225`) and `updatecheck.ShouldCheck` (`throttle.go:36`): stdout must be a real terminal (`root.go:~250`; tests pass buffers so false), version not "dev", `auto_update.enabled`, interval default 24h when <=0. Hooks run non-tty so `guard footers` and cloud init never hit the network even though only cloud init is annotated.
- Cancellation/budget: `Checker.run` uses `context.WithTimeout(Background, 2s)` (`checker.go:54-60`); a failed attempt still advances LastUpdateCheck (`recordAttempt`, `checker.go:~75`), so offline machines pay one call per interval. No cancel when the command ends; the goroutine is simply abandoned at process exit.
- `guard footers` is NOT exempt from the pre-run, so it passes through `userconfig.Load()` (`root.go:204`). It "never fails open" only because the error is swallowed (`return nil`). A config library whose load error aborts the root would make a malformed config.yaml turn the footer guard's exit 1 ("guard broke"), and hook passes status through. Keep config loading out of the guard path or keep the swallow.
- `agtk update` never reads the user config (see auto-update-config-does-not-gate-agtk-update); verified still-true: `update.go:67-79` goes IsDev -> provider.
- Config dir is shared: `githubapp.Dir()` = `userconfig.Dir()` (`credential.go:61`), `XDG_CONFIG_HOME` else `~/.config`, + `agentic-toolkit` (`loader.go:28-34,87-96`); githubapp forces it to 0700 and chmods it (`credential.go:47,106-112`) because the App private key lives there. Replacing userconfig with a config lib must keep the same directory name and env resolution or registered Apps become undiscoverable, and the lib must not create the dir with looser mode.
