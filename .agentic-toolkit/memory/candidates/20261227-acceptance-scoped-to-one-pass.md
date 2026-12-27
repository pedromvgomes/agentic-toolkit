---
about: "an owner acceptance is pass-scoped, keyed by a fingerprint that moves with the model's category and first quoted line; the only stated reason for the scope is a code comment"
saw:
  - source/toolkit/internal/triagecheck/record.go
  - source/toolkit/internal/reviewloop/acceptance.go
  - source/toolkit/internal/reviewrun/finding.go
  - docs/adr/0051-an-owner-may-accept-a-finding.md
  - .agentic-toolkit/catalog/skills/pr-review-resolver/references/triage.md
---

- ADR 0051 states the one-pass scope and weighs no alternative to it. The reason is in the comment on
  `checkAcceptance` (`record.go:1396-1399`): consent given at another head and for another risk does
  not carry over.
- `Acceptance.Covers` (`acceptance.go:39-47`) matches step and pass. `Finding.Fingerprint`
  (`finding.go:304-308`) hashes path, category, first non-empty quoted line.
- The triager answers only fix, dismiss or escalate (`triage.md:56`); `accept` is the Fixer's report
  decision. Its roles row (`triage.md:26`) withholds earlier passes and the ledger; ADR 0043 gives a
  reason for withholding from the reviewer only.
- Owner deferrals and prompt-injection clearances do persist across passes by fingerprint
  (`reviewloop/answers.go:88-91`, `triage.md:218-224`).
- `grep -rniE 'semantic|same defect|by meaning' docs/adr` found no trial of matching findings by
  meaning; ADR 0044 (near line 98) rejects folding findings across category strings.
