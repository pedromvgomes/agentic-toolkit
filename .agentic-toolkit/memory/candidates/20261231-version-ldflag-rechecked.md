---
about: "version stamp via buildinfo.version still holds; Makefile line numbers shifted"
saw:
  - Makefile
  - source/toolkit/.goreleaser.yaml
targets: version-ldflag-targets-a-library-symbol
verdict: still-true
---

`Makefile:4` is `VERSION := $(shell git describe ...)` and `Makefile:5` passes
`-X go.vipengele.org/cli/core/buildinfo.version`; `.goreleaser.yaml` passes the same symbol with `{{ .Tag }}`.
The library side and the test named in the note were not re-read.
