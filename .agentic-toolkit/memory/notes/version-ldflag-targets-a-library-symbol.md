---
name: version-ldflag-targets-a-library-symbol
kind: gotcha
description: The version is stamped with -X on go.vipengele.org/cli/core/buildinfo.version, a symbol in a library; a rename there silently yields a dev build.
anchors:
  - path: Makefile
    blob: df78659f00b1
  - path: source/toolkit/.goreleaser.yaml
    blob: a25ddd57bc54
  - path: source/toolkit/internal/selfupdate/selfupdate.go
    blob: c29c52d18d48
  - path: source/toolkit/internal/cli/tests/version_stamp_test.go
    blob: 041574e2fa7b
confidence: verified
---

Both `Makefile:5` (value is `git describe`) and `source/toolkit/.goreleaser.yaml:25` (value is `{{ .Tag }}`) pass
`-X go.vipengele.org/cli/core/buildinfo.version=`, and both values carry the tag's own `v`; the archive name uses the
bare `{{ .Version }}` (`.goreleaser.yaml:37`). `NewApp` reads the stamp with `buildinfo.Read()` (`cli/app.go:44`) and
`selfupdate.ReleaseVersion` (`selfupdate.go:63`) normalises what the update library sees: a bare version gets a `v`,
because the library would otherwise take it for a development build and never update, and a git-describe suffix is "dev".

`-X` to a symbol that does not exist is not a linker error, so a rename in the library silently yields "dev";
`TestMakeBuildStampsTheVersionAgtkReports` (`cli/tests/version_stamp_test.go:10`) builds with `make build
VERSION=v0.0.1` and catches it for the Makefile. Related: [[updater-archive-name-mirrors-goreleaser]].
