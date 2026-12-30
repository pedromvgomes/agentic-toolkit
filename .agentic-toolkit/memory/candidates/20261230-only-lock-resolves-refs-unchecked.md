---
about: "the stale note on which commands resolve refs live was opened and not re-checked"
saw:
  - source/toolkit/internal/bump/policy.go
targets: only-lock-resolves-refs
verdict: unchecked
---

The question was how releases tagged with a path prefix are seen, which turns on
`bump/policy.go` (`parseVersion` splits at the last `/`, `Newer` compares within one prefix) and
not on which commands resolve live. The note's `file:line` pointers were not read.
