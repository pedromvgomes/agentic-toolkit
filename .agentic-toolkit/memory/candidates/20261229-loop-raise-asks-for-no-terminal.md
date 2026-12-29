---
about: "`loop raise` asks for no terminal, so only the missing grant and the skills' wording keep an agent from raising a review phase's cap unasked"
saw:
  - source/toolkit/internal/cli/codereview_loop.go
  - .agentic-toolkit/catalog/settings/skill-permissions.yaml
  - docs/adr/0076-the-owners-word-raises-the-cap.md
---

`newCodeReviewLoopRaiseSpec` (`codereview_loop.go`) reads its flags and runs `reviewloop.Raise` without
looking at the standard streams, since a cloud session gives its owner no terminal (ADR 0076).
`skill-permissions.yaml` grants `loop begin`, `status`, `report` and `path` one by one and not `raise`, so
it meets a permission prompt where the permission mode asks. A phase takes ten passes at most. The note
`triage-ledger-is-writable-by-the-session` describes a terminal check that the code does not have.
