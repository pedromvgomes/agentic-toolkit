---
name: completion-refresh-follows-the-self-replace
kind: invariant
description: The completion refresh must generate from the newly installed binary (run in the update library's installed callback) and its failure must stay a warning.
anchors:
  - path: source/toolkit/internal/completioninstall/install.go
    blob: 19fccecd03f0
  - path: source/toolkit/internal/cli/update.go
    blob: 92626b030869
  - path: source/toolkit/internal/cli/tests/update_config_test.go
    blob: d8084bc8b708
confidence: verified
---

`completioninstall` does not generate the script itself: `defaultRun` (`completioninstall/install.go:242`) execs
`<exe> completion <shell>`, so the output reflects whichever binary sits at `exe`. After the update library installs a
release, its `WithInstalled` callback (`cli/update.go:25-33`) runs `refreshCompletion` (`cli/update.go:45`) with
`Executable: a.Installed.Path()`, so the script comes from the new binary, not from `os.Executable()` of the exiting
process; using the latter would write the old command tree and report success.

Non-fatal by construction: a failure is `inv.Warning(...)` and the callback returns nil (`cli/update.go:68-72`), because
the swap has already happened and an error would make a completed update read as failed.
`TestUpdateReplacesTheBinaryAndRefreshesCompletion` (`cli/tests/update_config_test.go:333`) checks the script was
written by the installed binary. `defaultRun` carries `nosemgrep`/`#nosec` on the exec line itself
(`install.go:243-244`); moving the exec into a helper re-opens the finding. Not checked: that the library only calls
the callback after the replace (library source not read). Related: [[completion-paths-are-implemented-twice]].
