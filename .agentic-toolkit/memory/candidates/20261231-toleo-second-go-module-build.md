---
about: "toleo.yml calls toleo-build.yml and toleo-ship.yml for every module, so each must succeed for the library, and each release worktree needs the environment of toleo init --release before its tests"
saw:
  - .github/workflows/toleo-build.yml
  - .github/workflows/toleo-ship.yml
  - .toleo.yaml
---

`.github/workflows/toleo-build.yml` and `toleo-ship.yml` choose the tag prefix by module and refuse
an unknown one; for `source/agentic-toolkit` nothing is built or signed and `assets` is `[]`.
The build loop evaluates `env -u GITHUB_ENV toleo init --release` in a subshell per release, because
values written to `GITHUB_ENV` reach only later steps.
`source/toolkit/internal/cli/tests/release_signing_test.go` asserts both chains.
