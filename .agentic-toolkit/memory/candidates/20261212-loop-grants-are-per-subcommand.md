---
about: "triage-ledger-is-writable-by-the-session: the settings pre-approve `triage *` as one pattern; the ledger's begin, status, report and path are `loop` subcommands, each granted by name, so `loop raise` prompts"
saw:
  - .agentic-toolkit/catalog/settings/skill-permissions.yaml
  - source/toolkit/internal/cli/codereview_triage.go
  - source/toolkit/internal/cli/tests/issue_permissions_stack_render_test.go
---

`.agentic-toolkit/catalog/settings/skill-permissions.yaml` grants `Bash(agtk code-review triage *)`
as one pattern, and `triage` holds only `record` (`source/toolkit/internal/cli/codereview_triage.go`),
so a subcommand added under `triage` is pre-approved at once. The ledger reads and writes the
skills need are `loop` subcommands, and each is granted by name: `loop begin *`, `loop status *`,
`loop report *` and `loop path *`. `loop raise` has no grant, so it prompts. The guard test is
`TestTheDefaultStackDoesNotPreApproveApprovingOrRegistering` in
`source/toolkit/internal/cli/tests/issue_permissions_stack_render_test.go`; a `loop *` wildcard
would fail it.

The owner raises a phase's pass cap with `agtk code-review loop raise`.
