---
about: "gofmt run from the repo root walks the Worker's node_modules, so the Makefile points it at source/toolkit while CI runs it from the root"
saw:
  - Makefile
  - .github/workflows/ci-build.yml
  - .gitignore
---

`make fmt` is `gofmt -s -w source/toolkit` and `make check` lists with `gofmt -s -l source/toolkit`
(Makefile, targets `fmt` and `check`). gofmt ignores neither `.gitignore` nor `node_modules`: an
unformatted Go file under `source/worker/node_modules` is listed by `gofmt -s -l .` run from the root.
The CI `lint` job runs that root form (.github/workflows/ci-build.yml, step `gofmt`), so a CI job that
installs npm packages before that step fails on them.
