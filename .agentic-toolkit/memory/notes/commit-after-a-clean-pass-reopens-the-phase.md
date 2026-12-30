---
name: commit-after-a-clean-pass-reopens-the-phase
kind: gotcha
description: Any commit made after a review pass is recorded costs another pass or ends the phase capped, whatever it contains, so post-record commits must land only where a later pass will read them.
anchors:
  - path: source/toolkit/internal/reviewloop/state.go
    blob: ca06f165949e
  - path: source/toolkit/internal/triagecheck/record.go
    blob: eec33dcc5ce2
  - path: .agentic-toolkit/catalog/skills/pr-review-resolver/references/triage.md
    blob: af5001722ff1
  - path: .agentic-toolkit/catalog/skills/pr-review-resolver/references/unattended.md
    blob: e612b4200a75
confidence: verified
---

`Ledger.state()` takes the last pass's `head_after` as the clean head
(`source/toolkit/internal/reviewloop/state.go:283`). A HEAD past it answers `review` with
`reopened: true` (`:294`), or `capped` with the commits listed as unreviewed once the passes reach
the cap (`:292`).

The commit cannot simply be moved before `record`: `record` refuses a commit in the step's range
that neither a reported fix nor `other_commits` names
(`source/toolkit/internal/triagecheck/record.go:528`).

Two places in the resolver skill depend on this
(`.agentic-toolkit/catalog/skills/pr-review-resolver/references/`):

- The GREEN sweep runs after `record`, and only when `status` answers `review` with a pass left
  after the next one (`triage.md:553-556`). A swept remark stays recorded `left` (`:568-569`).
- `unattended.md:100-101` commits the other threads' fixes after the sweep, outside every recorded
  step, with no such condition on `status`. Those commits can reopen or cap the phase.

See [[ledger-state-reads-the-last-pass]].
