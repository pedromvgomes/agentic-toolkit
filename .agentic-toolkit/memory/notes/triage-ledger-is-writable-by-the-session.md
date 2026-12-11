---
name: triage-ledger-is-writable-by-the-session
kind: gotcha
description: The triage ledger lives under the git common dir and nothing in the permission settings guards it, so no checker record can prove a person acted.
anchors:
  - path: source/toolkit/internal/triagecheck/triagecheck.go
    blob: 5f0e7eca97b8
  - path: definitions/settings/skill-permissions.yaml
    blob: 968b6ab22c29
  - path: docs/adr/0051-an-owner-may-accept-a-finding.md
    blob: 8bb87daefb26
confidence: verified
---

The ledger is written to `<git-common-dir>/agtk-review-ledger/<branch>/<phase>.json`
(`ledgerPath`, `source/toolkit/internal/triagecheck/triagecheck.go:247-257`). In an ordinary clone,
which includes every cloud session, that is `<repo>/.git`, inside the session's working directory.
`definitions/settings/skill-permissions.yaml` has no deny or prompt for a write there, and the
triage contract has the Fixer write deferral bodies into that directory
(`definitions/skills/pr-review-resolver/references/triage.md:135-136`).

The same file pre-approves `Bash(agtk code-review triage *)` as one pattern (`:25`), so a new
subcommand under `triage` is pre-approved too. A step that must stay behind a prompt has to live
outside the group, as `agtk code-review accept` and `raise-cap` do (`:4`).

So any record the checker keeps in the ledger can be forged by a session whose edits are
auto-approved. ADR 0051 (`docs/adr/0051-an-owner-may-accept-a-finding.md:42`) records owner
acceptance as trust-based for that reason. A design that needs a person's act to be unforgeable
must keep the evidence outside anything the session can write; this repo's settings do not.
