---
about: "bump check reads a root stacks/ only when bump.catalog is set and the namespace stacks directory is absent, and it skips files that are not stacks instead of failing"
saw:
  - source/toolkit/internal/bump/scan.go
  - source/toolkit/internal/cli/bumpcheck.go
  - source/toolkit/internal/bump/tests/scan_test.go
---

`scanStacksDir` in `source/toolkit/internal/bump/scan.go` returns `stack.StacksDir` when it exists and otherwise a root `stacks/` that holds a stack-shaped file. Inside the root directory `hasStackShape` decides per file: `extends` makes a stack, otherwise every top-level key must be a Stack key with at least one category key, and a `root` beside a near-miss category key (`skill`) is a candidate so its strict parse fails. Everything else (a Kubernetes Role, a Helm template, a playbook list) goes to `Scan.Skipped`, which `bumpcheck.go` prints as a note and lists under `skipped` in `--json`. No key rule can both fail a mis-keyed stack and skip unrelated YAML such as `root: public` with `port: 8080`; the tests in `source/toolkit/internal/bump/tests/scan_test.go` pin each case.
