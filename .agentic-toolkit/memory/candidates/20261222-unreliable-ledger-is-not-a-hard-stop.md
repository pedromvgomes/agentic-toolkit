---
about: "an unreliable triage ledger is terminal only for an honest caller, and only session-authored reports are ever judged"
saw:
  - source/toolkit/internal/reviewloop/ledger.go
  - source/toolkit/internal/triagecheck/record.go
  - source/toolkit/internal/triagecheck/triagecheck.go
---

`MarkUnreliable` (`reviewloop/ledger.go:222`) stores a reason string only; nothing of the rejected
report is kept. `load` (`ledger.go`, `IsAncestor(last, head)`) treats a ledger whose last recorded
head left the branch history as lost, so `begin` sets it aside, unreliable mark included (needs at
least one recorded step). Deleting the file or switching branch name does the same
(`keepsStoredCap` comment, `reviewloop.go`). The verdicts file is passed by the session
(`record --verdicts`), so the checker never sees the verifier's own answer.
`recordCheck` makes no `c.form` calls: every Dismissal check violation is terminal, including an
overturn with no fix reported (`record.go` `matchCheckFixes`).
Form refusals lock nothing, so a resubmission after one may change findings, category or severity.
