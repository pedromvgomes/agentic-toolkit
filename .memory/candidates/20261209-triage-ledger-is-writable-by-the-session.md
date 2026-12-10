---
about: "The triage ledger lives under the git common dir and nothing in the permission settings guards it, so no checker record can prove a person acted"
saw:
  - source/toolkit/internal/triagecheck/triagecheck.go
  - definitions/settings/skill-permissions.yaml
  - docs/adr/0051-an-owner-may-accept-a-finding.md
---

The ledger is written to `<git-common-dir>/agtk-review-ledger/<branch>/<phase>.json` (`ledgerPath` in
`source/toolkit/internal/triagecheck/triagecheck.go`). In an ordinary clone, which includes every
cloud session, that is `<repo>/.git`, inside the session's working directory. Nothing in
`definitions/settings/skill-permissions.yaml` denies or prompts a write there, and the triage
contract itself has the Fixer write deferral bodies into that directory
(`definitions/skills/pr-review-resolver/references/triage.md`).

The same file pre-approves `Bash(agtk code-review triage *)` as one pattern, so a new subcommand
under `triage` is pre-approved too. A step that must stay behind a prompt has to live outside the
group, as `agtk code-review accept` does.

What follows: any record the checker keeps in the ledger can be forged by a session whose edits are
auto-approved. ADR 0051 (`docs/adr/0051-an-owner-may-accept-a-finding.md`) records owner acceptance
as trust-based for that reason. A design that needs a person's act to be unforgeable has to keep
the evidence outside anything the session can write, which this repo's settings do not do.
