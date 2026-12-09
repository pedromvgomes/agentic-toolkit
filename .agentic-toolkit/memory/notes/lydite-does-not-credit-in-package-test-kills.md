---
name: lydite-does-not-credit-in-package-test-kills
kind: gotcha
description: CI's lydite mutation run reported as survived two mutants that only an in-package test kills, so whatever must kill a mutant is asserted from the external tests package or the line carries an exclude marker.
anchors:
  - path: source/toolkit/internal/cloudinit/git.go
    blob: c0190bbb31f3
  - path: source/toolkit/internal/cloudinit/git_test.go
    blob: f6bf347a92e0
  - path: .lydite/components.yml
    blob: e08780405fc9
confidence: suspect
---

`source/toolkit/internal/cloudinit` has in-package tests (`package cloudinit` at
`source/toolkit/internal/cloudinit/git_test.go:1`) beside its external ones in `cloudinit/tests/`.
The mutants at `source/toolkit/internal/cloudinit/git.go:104` and `:106` (the `""` in
`return "", fmt.Errorf(...)` replaced by another string) fail `git_test.go` when applied by hand,
while `cloudinit/tests` still passes. CI's mutation log for the same commit listed both as
survived until the markers were added.

`suspect` because the cause is inferred from that one observation: lydite's source was not read,
and the CI log is not something this repo records. What is checkable is the outcome. A value
returned beside a non-nil error that every caller discards cannot be observed through the public
API, so those lines carry `// [lydite:exclude_from_mutation][reason]`: `git.go:59`, `:69`
(`workTree`), `:85` (`hasLocal`), `:104`, `:106` (`git`).

The working rule: assert in the external test package whatever has to kill a mutant. An
in-package test still pins the value, it just may not count toward the CI verdict. Lydite lists
each marker as a referral a person clears.
