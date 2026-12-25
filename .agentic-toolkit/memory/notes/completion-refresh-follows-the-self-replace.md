---
name: completion-refresh-follows-the-self-replace
kind: invariant
description: The completion refresh must generate from the newly installed binary (run in the update library's installed callback) and its failure must stay a warning.
anchors:
  - path: source/toolkit/internal/cli/update.go
    blob: 6e943fc66f0b
  - path: source/toolkit/internal/cli/tests/update_config_test.go
    blob: fc4bd791199e
confidence: verified
---

After the update library installs a release, its `WithInstalled` callback (`cli/update.go:22-30`) calls
`refreshCompletion(inv, a.Installed.Path(), ...)` (`:27`), which hands that path to the library's
`completioninstall.Install` as `ExecutablePath` (`:56`). The script therefore comes from the new binary, not from
`os.Executable()` of the exiting process; using the latter would write the old command tree and report success.

Non-fatal by construction: a failure is `inv.Warning(...)` (`cli/update.go:60-62`) and the callback returns nil (`:28`),
because the swap has already happened and an error would make a completed update read as failed.
`TestUpdateReplacesTheBinaryAndRefreshesCompletion` (`cli/tests/update_config_test.go:368`) checks the script was
written by the installed binary. `completioninstall` is a library package (`go.vipengele.org/cli/spec`), so where the
script goes is not decided in this repo; `install.sh` is rendered by the update library too and
`TestInstallScriptIsWhatInstallscriptRenders` (`cli/tests/install_script_test.go:36`) fails on a hand edit.
