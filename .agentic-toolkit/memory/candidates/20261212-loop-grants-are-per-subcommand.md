---
about: "triage-ledger-is-writable-by-the-session: the settings pre-approve `triage *` as one pattern, but the ledger's begin, status and path now live under `loop` and are granted one subcommand each, so `loop raise` stays behind a prompt; `raise-cap` does not exist"
saw:
  - .agentic-toolkit/catalog/settings/skill-permissions.yaml
  - source/toolkit/internal/cli/codereview_triage.go
  - source/toolkit/internal/cli/tests/issue_permissions_stack_render_test.go
---

`.agentic-toolkit/catalog/settings/skill-permissions.yaml` grants `Bash(agtk code-review triage *)`
as one pattern, and `triage` holds only `record` (`source/toolkit/internal/cli/codereview_triage.go`),
so a subcommand added under `triage` is pre-approved at once. The ledger reads and writes the
skills need are under `loop`, and each is granted by name: `loop begin *`, `loop status *` and
`loop path *`. `loop raise` has no grant, so it prompts. The guard test is
`TestTheDefaultStackDoesNotPreApproveApprovingOrRegistering` in
`source/toolkit/internal/cli/tests/issue_permissions_stack_render_test.go`; a `loop *` wildcard
would fail it.

The owner's cap-raising command is `agtk code-review loop raise`. `raise-cap` and
`triage begin|status|path` are not commands; the note's mention of `raise-cap` should read
`loop raise`.
