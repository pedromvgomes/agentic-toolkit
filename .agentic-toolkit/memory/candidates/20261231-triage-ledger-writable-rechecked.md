---
about: "the two ledger homes are as described; line pointers shifted; skill and test pointers not re-read"
saw:
  - source/toolkit/internal/reviewloop/home.go
targets: triage-ledger-is-writable-by-the-session
verdict: still-true
---

`homeOf` is `home.go:44`, `branchLedgerPath` `home.go:232`, `keepsStoredCap` `reviewloop.go:302`.
Only the Go claims were re-checked.
