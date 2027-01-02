---
about: "Ledger.state() still reads the last pass; line pointers shifted"
saw:
  - source/agentic-toolkit/reviewloop/state.go
targets: ledger-state-reads-the-last-pass
verdict: still-true
---

`State()` `state.go:232`, `check["then"]` `:282`, `cleanAt` from `head_after` `:294`,
`sinceLastPass` `:493`, `ending` `:515`; `mdText` `source/toolkit/internal/reviewloop/report.go:747`.
