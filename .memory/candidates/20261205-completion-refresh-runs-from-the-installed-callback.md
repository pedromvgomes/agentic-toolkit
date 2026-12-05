---
about: "Completion refresh after update now runs in the update library's WithInstalled callback against the new binary path, and a failure is only a warning"
saw:
  - source/toolkit/internal/cli/update.go
  - source/toolkit/internal/completioninstall/install.go
  - source/toolkit/internal/cli/tests/update_config_test.go
targets: completion-refresh-follows-the-self-replace
verdict: still-true
---
Invariant holds, mechanism moved. `runUpdate` is gone; the library installs, then calls the `installed`
callback (`cli/update.go:25-33`) which runs `refreshCompletion` with `Executable: a.Installed.Path()`
(`:55-79`), so the generated script comes from the new binary rather than from `os.Executable()` of the
process that is exiting. Non-fatal: failure is `inv.Warning(...)` and the callback returns nil (`:68-72`).
`TestUpdateReplacesTheBinaryAndRefreshesCompletion` (`cli/tests/update_config_test.go:333`) checks the
script was written by the installed binary. `defaultRun` still carries `nosemgrep`/`#nosec` on the exec
line (`completioninstall/install.go:243-244`). Not checked: the library's guarantee that the callback runs
only after the replace (library source not read).
