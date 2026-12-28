---
about: "gofmt at the repo root walks node_modules, and make check rewrites what it finds there"
saw:
  - Makefile
  - .github/workflows/ci-build.yml
  - .gitignore
---

`make fmt` is `gofmt -s -w .` and `make check` depends on it, then runs `gofmt -s -l .`
(Makefile, targets `fmt` and `check`). The CI `lint` job runs `gofmt -s -l .` at the root
(.github/workflows/ci-build.yml, step `gofmt`). gofmt ignores neither `.gitignore` nor
`node_modules`: an unformatted `source/worker/node_modules/x/a.go` in a scratch tree was listed
by `gofmt -s -l .` run from its root. So `make check` edits installed packages in place (and fails
on one that does not parse), and a CI job that installs npm packages before that step fails on them.
