---
name: auto-update-config-does-not-gate-agtk-update
kind: gotcha
description: "auto_update config affects only the background update check; an explicit `agtk update` ignores it, so enabled: false does not stop outbound release traffic."
anchors:
  - path: source/toolkit/internal/config/config.go
    blob: fe0ac42e0332
  - path: source/toolkit/internal/selfupdate/selfupdate.go
    blob: c29c52d18d48
  - path: source/toolkit/internal/cli/app.go
    blob: 3ec3773901b9
  - path: source/toolkit/internal/cli/update.go
    blob: 6e943fc66f0b
confidence: verified
---

`selfupdate.ApplyAutoUpdate` (`selfupdate/selfupdate.go:86-89`, which sets `DisableCheck`) is called only from the
pre-run built by `updateCheckHooks` (`cli/app.go:75`, call at `:83`), on a copy of the base `update.Config`; the `update`
command's spec (`newUpdateSpec(upd)`, `cli/app.go:63`) receives the unmodified base. So `auto_update.enabled: false`
stops only the implicit background check; an explicit `agtk update` still hits the network. The doc on
`config.AutoUpdate` says so ("`agtk update`, run explicitly, checks whatever it says", `config/config.go:68-69`). A user in
a locked-down environment who sets `enabled: false` still gets a network call the moment anyone types `agtk update`.
See [[update-check-exemption-keys-off-an-annotation]].
