---
name: triage-ledger-is-writable-by-the-session
kind: gotcha
description: The review ledger is writable by the session, so no record proves a person acted; person-only commands, loop raise included, rely on having no grant and ask for no terminal.
anchors:
  - path: source/toolkit/internal/reviewloop/home.go
    blob: 75feede74c46
  - path: source/toolkit/internal/reviewloop/reviewloop.go
    blob: 2e784661a7cb
  - path: source/toolkit/internal/cli/codereview_loop.go
    blob: f0f7bf08fe02
  - path: .agentic-toolkit/catalog/settings/skill-permissions.yaml
    blob: 4a525274aee7
  - path: source/toolkit/internal/cli/tests/issue_permissions_stack_render_test.go
    blob: 2555ed5ff27a
  - path: docs/adr/0051-an-owner-may-accept-a-finding.md
    blob: 123adaff6aaa
confidence: suspect
---

The two phases keep their ledger in different places (`homeOf`,
`source/toolkit/internal/reviewloop/home.go:44`):

- `local` is the file `<git-common-dir>/agtk-review-ledger/<branch>/local.json` (`branchLedgerPath`,
  `home.go:232`). In an ordinary clone, which includes every cloud session, that is under
  `<repo>/.git`, inside the session's working directory.
  `.agentic-toolkit/catalog/settings/skill-permissions.yaml` has no deny or prompt for a write there,
  and the Fixer writes deferral bodies into that directory
  (`.agentic-toolkit/catalog/skills/pr-review-resolver/references/triage.md:280-282`).
- `pr` is on the branch `agtk-state` of `origin`, which any session that can push can write
  (`docs/adr/0051-an-owner-may-accept-a-finding.md:77-78`).

So any record in the ledger can be forged by a session whose edits are auto-approved. ADR 0051
(`:42`) records owner acceptance as trust-based for that reason. A design that needs a person's act
to be unforgeable must keep the evidence outside anything the session can write.

What keeps a person-only command behind a prompt is the absence of a grant:

- `Bash(agtk code-review triage *)` is one pattern (`skill-permissions.yaml:29`), so a new
  subcommand under `triage` is pre-approved too. `accept` lives outside that group (`:4`).
- The `loop` subcommands are granted one by one: `begin`, `status`, `report`, `path` (`:32-35`).
  `loop raise` has none. A `loop *` wildcard would pre-approve it and fail
  `TestTheDefaultStackDoesNotPreApproveApprovingOrRegistering`
  (`issue_permissions_stack_render_test.go:178`).

`loop raise` reads its flags and calls `reviewloop.Raise` without looking at the standard streams,
since a cloud session gives its owner no terminal
(`source/toolkit/internal/cli/codereview_loop.go:182-196`,
`docs/adr/0076-the-owners-word-raises-the-cap.md`). So the missing grant and the skills' wording are
all that keep an agent from raising a cap unasked, and a phase takes ten passes at most. On a readable
ledger `begin --max` above the stored cap is refused (`keepsStoredCap`,
`source/toolkit/internal/reviewloop/reviewloop.go:302`).
