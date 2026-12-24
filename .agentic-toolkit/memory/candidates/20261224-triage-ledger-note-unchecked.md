---
about: "triage ledger note only partly re-checked"
saw:
  - .agentic-toolkit/catalog/settings/skill-permissions.yaml
targets: triage-ledger-is-writable-by-the-session
verdict: unchecked
---

Confirmed only that skill-permissions.yaml describes `loop raise` and `accept` as staying behind a
prompt and grants `triage *` and `loop begin|status` one by one. Ledger path and code pointers were
not read.
