---
name: gofmt-from-the-root-walks-node-modules
kind: gotcha
description: gofmt run from the repo root also reads the Worker's node_modules; the Makefile points it at source/toolkit, while the CI lint job runs it from the root.
anchors:
  - path: Makefile
    blob: 07ee1ba7607a
  - path: .github/workflows/ci-build.yml
    blob: 63c053373078
confidence: verified
---

`make fmt` and `make check` run gofmt on `source/toolkit` (`Makefile:29`, `:40-42`), and the comment at
`Makefile:26` says why: from the root gofmt reads more than the module. The CI `gofmt` step runs
`gofmt -s -l .` (`.github/workflows/ci-build.yml:25-29`). gofmt honours no `.gitignore`, so a CI job that
installs npm packages before that step would fail on an unformatted Go file under
`source/worker/node_modules`.
