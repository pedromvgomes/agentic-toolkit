---
about: "Any commit made after a recorded pass reopens a clean phase or caps it, so post-record fixes must land where a later pass reads them"
saw:
  - source/toolkit/internal/triagecheck/triagecheck.go
  - definitions/skills/pr-review-resolver/references/triage.md
  - definitions/skills/pr-review-resolver/references/unattended.md
---

`state` in `triagecheck.go` (around lines 706-719) takes the last step's `head_after` as the clean head. A HEAD past it answers `review` with `reopened: true`, or `capped` with the commits listed as unreviewed once the passes reach the cap, and `implement-backlog-item` stops an item whose `local` phase ends `capped` as failed. A commit made after `record` therefore costs a pass or ends the phase, whatever it contains.

`record` also refuses any commit in a step's range that no `fixed` entry names, so a commit cannot be moved before `record` without a `fixed` entry naming it; a GREEN remark's report entry may end `fixed` naming such a commit. The "Sweeping GREEN remarks" section of `triage.md` keeps the sweep after `record`, only when `status` answers `review` with a pass left after the next, so the next pass reads its commits. `record` writes each GREEN remark into the ledger before the sweep, so a swept remark stays recorded `left`.

`unattended.md` step 5 commits the other threads' fixes after `record` regardless of `status`, so those commits have the same effect and are not covered by that rule.
