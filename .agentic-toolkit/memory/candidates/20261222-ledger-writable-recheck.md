---
about: "the triage ledger is still writable by the session; the pointers moved"
saw:
  - source/toolkit/internal/reviewloop/ledger.go
  - .agentic-toolkit/catalog/settings/skill-permissions.yaml
targets: triage-ledger-is-writable-by-the-session
verdict: still-true
---

`ledgerPath` is in `source/toolkit/internal/reviewloop/ledger.go`, not triagecheck.go. The settings
definition is at `.agentic-toolkit/catalog/settings/skill-permissions.yaml`.
