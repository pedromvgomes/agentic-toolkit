---
name: triage-ledger-is-writable-by-the-session
kind: gotcha
description: The review ledger lives under the git common dir and nothing guards it, so no ledger record proves a person acted; person-only commands rely on having no grant, and loop raise also on a terminal check.
anchors:
  - path: source/toolkit/internal/reviewloop/ledger.go
    blob: 689fbe4f6c7c
  - path: source/toolkit/internal/reviewloop/reviewloop.go
    blob: c3c799cbfb37
  - path: source/toolkit/internal/cli/codereview_loop.go
    blob: 65f5edcc21d4
  - path: .agentic-toolkit/catalog/settings/skill-permissions.yaml
    blob: 279abe255d08
  - path: source/toolkit/internal/cli/tests/issue_permissions_stack_render_test.go
    blob: b0b76408288e
  - path: docs/adr/0051-an-owner-may-accept-a-finding.md
    blob: a8b52632c9c6
confidence: verified
---

The ledger is written to `<git-common-dir>/agtk-review-ledger/<branch>/<phase>.json`
(`ledgerPath`, `source/toolkit/internal/reviewloop/ledger.go:357-366`). In an ordinary clone,
which includes every cloud session, that is `<repo>/.git`, inside the session's working directory.
`.agentic-toolkit/catalog/settings/skill-permissions.yaml` has no deny or prompt for a write there,
and the Fixer writes deferral bodies into that directory
(`.agentic-toolkit/catalog/skills/pr-review-resolver/references/triage.md:247-251`).

So any record in the ledger can be forged by a session whose edits are auto-approved. ADR 0051
(`docs/adr/0051-an-owner-may-accept-a-finding.md:42`) records owner acceptance as trust-based for
that reason. A design that needs a person's act to be unforgeable must keep the evidence outside
anything the session can write.

What keeps a person-only command behind a prompt is the absence of a grant:

- `Bash(agtk code-review triage *)` is one pattern (`skill-permissions.yaml:25`), so a new
  subcommand under `triage` is pre-approved too. `accept` lives outside that group (`:4`).
- The `loop` subcommands are granted one by one: `begin`, `status`, `report`, `path` (`:26-29`).
  `loop raise` has none. A `loop *` wildcard would pre-approve it and fail
  `TestTheDefaultStackDoesNotPreApproveApprovingOrRegistering`
  (`issue_permissions_stack_render_test.go:175`).

`loop raise` also refuses unless stdin and stdout are both terminals
(`source/toolkit/internal/cli/codereview_loop.go:194`). That checks for a terminal, not a person: a
pty wrapper (`script`, `expect`) would satisfy it. Nothing else in the CLI lifts a stored cap:
`begin --max` above it is refused (`keepsStoredCap`, `reviewloop.go:275`), so a phase opened with a
mistaken `--max 1` stays capped until a person raises it.
