---
about: "a lost pr ledger still restarts with no entries or answers"
saw:
  - source/toolkit/internal/reviewloop/reviewloop.go
targets: a-lost-pr-ledger-forgets-its-entries
verdict: still-true
---

`readForBegin` is at `reviewloop.go:241`; the new document with empty entries at `:272-273`,
`carried_in` at `:276`, asked questions at `:281`. `answers` is not carried. `RejectReport` is
`ledger.go:426`.
