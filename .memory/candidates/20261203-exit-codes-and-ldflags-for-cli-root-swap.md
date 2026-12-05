---
about: "Couplings the vipengele App keeps: version is stamped by -X on go.vipengele.org/cli/core/buildinfo.version in Makefile and .goreleaser.yaml (goreleaser adds the v); update --check exit 10 is the update library's; completion is the library's and is refreshed after update"
saw:
  - Makefile
  - .goreleaser.yaml
  - source/toolkit/internal/cli/app.go
  - source/toolkit/internal/cli/update.go
  - source/toolkit/internal/selfupdate/selfupdate.go
  - source/toolkit/internal/cli/tests/version_stamp_test.go
  - source/toolkit/internal/cli/jsonout.go
  - agentic/skills/release/SKILL.md
---
- Exit codes: see 20261205-exit-codes-and-help-stream-under-vipengele (usage 2, `guard footers` 2 by
  opt-in, `pr wait` action needed 8, `update --check` 10 from `updatecmd.ExitUpdateAvailable`).
  The one in-repo reader of 10 is `agentic/skills/release/SKILL.md:113,121` (a person or agent reads it,
  nothing branches on it).
- Version stamp: `-X go.vipengele.org/cli/core/buildinfo.version=` at `Makefile:5` (value is `git
  describe`, so `v`-prefixed) and `.goreleaser.yaml:26` (`v{{ .Version }}`, the `v` is added there
  because goreleaser's `.Version` is bare). `NewApp` reads it with `buildinfo.Read()` (`cli/app.go:35`).
  `selfupdate.ReleaseVersion` (`selfupdate.go:57-62`) adds a `v` to a bare version, since the update
  library takes a bare one for a development build and never updates. `-X` to a symbol that does not
  exist is not a linker error, so a rename silently yields "dev"; `TestMakeBuildStampsTheVersionAgtkReports`
  (`cli/tests/version_stamp_test.go:14`) builds with `make build VERSION=v0.0.1` and fails if `agtk
  version` says dev.
- JSON: every `--json` carries `version: 1` (`cli/jsonout.go`), `workflow_show.schema.json` is under
  `cli/`; unchanged by the App move.
- Completion: `agtk completion <shell>` comes from `vcli.WithCompletion()` (`cli/app.go:47`).
  `completioninstall` still execs the on-disk binary (`completioninstall/install.go:242-244`); after an
  update it runs from the library's `WithInstalled` callback (`cli/update.go:25-33`, `refreshCompletion`
  `:55-79`), pointed at `a.Installed.Path()`, and a failure is `inv.Warning`, not an error.
- Self-replace is the update library's (`go.vipengele.org/update`); agtk supplies `selfupdate.Config`:
  asset template `{name}_{version}_{os}_{arch}.{ext}`, tar.gz, `checksums.txt` and the embedded
  `minisign.pub` (`selfupdate/selfupdate.go:23-50`). There is no `internal/updater`, `internal/version` or
  `internal/updatecheck` any more.
