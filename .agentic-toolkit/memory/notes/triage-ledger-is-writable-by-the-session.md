---
name: triage-ledger-is-writable-by-the-session
kind: gotcha
description: The review ledger (local phase under the git common dir, pr phase on the remote's agtk-state branch) is unguarded, so no ledger record proves a person acted; person-only commands rely on having no grant, and loop raise also on a terminal check.
anchors:
  - path: source/toolkit/internal/reviewloop/home.go
    blob: 75feede74c46
  - path: source/toolkit/internal/reviewloop/reviewloop.go
    blob: f3020406ca10
  - path: source/toolkit/internal/cli/codereview_loop.go
    blob: 6c386a978dce
  - path: .agentic-toolkit/catalog/settings/skill-permissions.yaml
    blob: af9e088c2345
  - path: source/toolkit/internal/cli/tests/issue_permissions_stack_render_test.go
    blob: 2555ed5ff27a
  - path: docs/adr/0051-an-owner-may-accept-a-finding.md
    blob: aca2cb812466
confidence: suspect
---

The two phases keep their ledger in different places (`homeOf`,
`source/toolkit/internal/reviewloop/home.go:44`):

- `local` is the file `<git-common-dir>/agtk-review-ledger/<branch>/local.json` (`branchLedgerPath`,
  `home.go:232`). In an ordinary clone, which includes every cloud session, that is under
  `<repo>/.git`, inside the session's working directory.
  `.agentic-toolkit/catalog/settings/skill-permissions.yaml` has no deny or prompt for a write there,
  and the Fixer writes deferral bodies into that directory
  (`.agentic-toolkit/catalog/skills/pr-review-resolver/references/triage.md:268-273`).
- `pr` is on the branch `agtk-state` of `origin`, which any session that can push can write
  (`docs/adr/0051-an-owner-may-accept-a-finding.md:77-78`).

So any record in the ledger can be forged by a session whose edits are auto-approved. ADR 0051
(`:42`) records owner acceptance as trust-based for that reason. A design that needs a person's act
to be unforgeable must keep the evidence outside anything the session can write.

What keeps a person-only command behind a prompt is the absence of a grant:

- `Bash(agtk code-review triage *)` is one pattern (`skill-permissions.yaml:28`), so a new
  subcommand under `triage` is pre-approved too. `accept` lives outside that group (`:4`).
- The `loop` subcommands are granted one by one: `begin`, `status`, `report`, `path` (`:31-34`).
  `loop raise` has none. A `loop *` wildcard would pre-approve it and fail
  `TestTheDefaultStackDoesNotPreApproveApprovingOrRegistering`
  (`issue_permissions_stack_render_test.go:178`).

`loop raise` also refuses unless stdin and stdout are both terminals
(`source/toolkit/internal/cli/codereview_loop.go:203`). That checks for a terminal, not a person: a
pty wrapper (`script`, `expect`) would satisfy it. On a readable ledger `begin --max` above the
stored cap is refused (`keepsStoredCap`, `source/toolkit/internal/reviewloop/reviewloop.go:301`), so a
phase opened with a mistaken `--max 1` stays capped until a person raises it.
