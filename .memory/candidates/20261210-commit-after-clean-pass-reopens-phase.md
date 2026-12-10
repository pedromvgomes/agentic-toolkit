---
about: "Any commit made after a recorded pass reopens a clean phase or caps it, so post-record fixes must land where a later pass reads them"
saw:
  - source/toolkit/internal/triagecheck/triagecheck.go
  - definitions/skills/pr-review-resolver/references/triage.md
  - definitions/skills/pr-review-resolver/references/unattended.md
---

`state` in `triagecheck.go` (around lines 706-719) takes the last step's `head_after` as the clean head. A HEAD past it answers `review` with `reopened: true`, or `capped` with the commits listed as unreviewed once the passes reach the cap, and `implement-backlog-item` stops a `capped` item as failed. A commit made after `record` therefore costs a pass or ends the phase, whatever it contains.

`record` also refuses any commit in a step's range that no `fixed` entry names, so a commit cannot be moved before `record` to avoid this. The "Sweeping GREEN remarks" section of `triage.md` is written around both facts: the sweep runs after `record`, only when `status` answers `review`, so the next pass reads its commits.

`unattended.md` step 5 commits the other threads' fixes after `record` regardless of `status`, so those commits have the same effect and are not covered by that rule.
