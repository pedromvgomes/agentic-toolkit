---
about: "a second Go module that toolkit requires needs go.work in PR CI and `toleo init --release` in toleo-build.yml, because the dependent is built before the dependency is tagged"
saw:
  - .github/workflows/toleo-build.yml
  - .github/workflows/ci-test.yml
  - .toleo.yaml
---

Read in toleo at pseudo-version v0.0.0-20261229024512-9c0924adcb72 (`source/toleo`):
`internal/platform/githubactions/render.go:280-289` makes a dependent's build job wait only for the
dependency's build job, so no tag of the dependency exists then. `internal/initcmd/release.go` and
`internal/language/golang/resolve.go` give `toleo init --release` (GOWORK=off plus a file GOPROXY of
planned versions). `.github/workflows/toleo-build.yml` runs no such step.
`internal/language/golang/tidy.go` refuses a require of an `assets` module, so the library is `registry`.
Experiment with go1.27.5: in a go.work, a require of an untagged nested-module version builds, but
`go mod download` in the module dir fails (GoReleaser's before hook runs it).
`internal/guard/guard.go:26-29` makes any `replace` a violation.
CI (`ci-build.yml`, `ci-test.yml`) never creates a go.work.
