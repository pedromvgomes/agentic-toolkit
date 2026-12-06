---
about: "auto_update config affects only the background check; explicit agtk update ignores it. Re-checked after the userconfig package was replaced by internal/config"
saw:
  - source/toolkit/internal/config/config.go
  - source/toolkit/internal/selfupdate/selfupdate.go
  - source/toolkit/internal/cli/app.go
  - source/toolkit/internal/cli/update.go
targets: auto-update-config-does-not-gate-agtk-update
verdict: still-true
---
Claim holds, all pointers moved and the doc comment was fixed. `config.AutoUpdate` now says "`agtk
update`, run explicitly, checks whatever it says" (`config/config.go`). `selfupdate.ApplyAutoUpdate` is
called only from the pre-run of `updateCheckHooks` (`cli/app.go:77-79`), on a copy of the base config;
`newUpdateSpec(upd)` (`cli/update.go:17`) receives the unmodified base. So `enabled: false` stops only the
background check. The "doc comment oversells" part of the note is now-false; the behavioural gotcha stands,
without the code-doc mismatch. `internal/userconfig` is deleted.
