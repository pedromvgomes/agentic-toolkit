---
name: version-ldflag-targets-a-library-symbol
kind: gotcha
description: The version is stamped with -X on go.vipengele.org/cli/core/buildinfo.version, a symbol in a library; a rename there silently yields a dev build, and goreleaser's v prefix is added by hand.
anchors:
  - path: Makefile
    blob: 36b2d04e6473
  - path: .goreleaser.yaml
    blob: a75487245dc7
  - path: source/toolkit/internal/selfupdate/selfupdate.go
    blob: ca0024e92874
  - path: source/toolkit/internal/cli/tests/version_stamp_test.go
    blob: 75e8f294cab4
confidence: verified
---

Both `Makefile:5` (value is `git describe`, so `v`-prefixed) and `.goreleaser.yaml:26` pass
`-X go.vipengele.org/cli/core/buildinfo.version=`. goreleaser's `.Version` is bare, so the `v` is added in the template
(`v{{ .Version }}`), while the archive name uses the bare one. `NewApp` reads it with `buildinfo.Read()`
(`cli/app.go:44`) and `selfupdate.ReleaseVersion` (`selfupdate.go:62`) normalises what the update library sees: a bare
stamp is taken for a development build by the library and would never update, and a git-describe suffix is "dev".

`-X` to a symbol that does not exist is not a linker error, so a rename in the library silently yields "dev";
`TestMakeBuildStampsTheVersionAgtkReports` (`cli/tests/version_stamp_test.go`) builds with `make build VERSION=v0.0.1`
and fails if `agtk version` says dev. Related: [[updater-archive-name-mirrors-goreleaser]].
