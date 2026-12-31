---
about: "Ledger.state() still reads the last pass; line pointers shifted"
saw:
  - source/toolkit/internal/reviewloop/state.go
targets: ledger-state-reads-the-last-pass
verdict: still-true
---

`state()` `state.go:223`, `check["then"]` `:273`, `cleanAt` from `head_after` `:285`,
`sinceLastPass` `:455`, `ending` `:477`, `mdText` `report.go:745`.
