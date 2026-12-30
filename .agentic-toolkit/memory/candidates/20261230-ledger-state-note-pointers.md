---
about: "Ledger.state still reads from the last pass; pointers moved"
saw:
  - source/toolkit/internal/reviewloop/state.go
targets: ledger-state-reads-the-last-pass
verdict: still-true
---

`state()` `state.go:223`, `sinceLastPass` `:455`, `ending` `:477` (base is the pass's
`head_before`), clean head is `head_after` `:285`, `check` with `then` `:267-277`.
