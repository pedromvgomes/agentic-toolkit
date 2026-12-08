---
name: auto-update-config-does-not-gate-agtk-update
kind: gotcha
description: "auto_update config affects only the background update check; an explicit `agtk update` ignores it, so enabled: false does not stop outbound release traffic."
anchors:
  - path: source/toolkit/internal/config/config.go
    blob: c8533a91c343
  - path: source/toolkit/internal/selfupdate/selfupdate.go
    blob: ca0024e92874
  - path: source/toolkit/internal/cli/app.go
    blob: 83a9a0f01176
  - path: source/toolkit/internal/cli/update.go
    blob: 92626b030869
confidence: verified
---

`selfupdate.ApplyAutoUpdate` is called only from the pre-run of `updateCheckHooks` (`cli/app.go:75`), on a copy of the
base `update.Config`; the `update` command's spec (`newUpdateSpec(upd)`, `cli/update.go`) receives the unmodified base.
So `auto_update.enabled: false` (which disables the check, `selfupdate.go:67-70`) stops only the implicit background
check; an explicit `agtk update` still hits the network. The doc on `config.AutoUpdate` now says so ("`agtk update`, run
explicitly, checks whatever it says", `config/config.go`), so the old code-doc mismatch is closed and the behavioural
gotcha is what remains: a user in a locked-down environment who sets `enabled: false` still gets a network call the
moment anyone types `agtk update`. `internal/userconfig` no longer exists. See [[update-check-exemption-keys-off-an-annotation]].
