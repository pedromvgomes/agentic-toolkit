---
about: "ledger-state-reads-the-last-pass: Ledger.state() derives capped/stalled from the last pass plus the Dismissal checks recorded after it, and answers check with then=<ending> while dismissals await; a check step must never make the phase read clean"
saw:
  - source/toolkit/internal/reviewloop/state.go
  - source/toolkit/internal/reviewloop/report.go
  - docs/adr/0061-a-capped-phase-still-finishes-its-replies.md
---

`Ledger.state()` in `source/toolkit/internal/reviewloop/state.go` reads the phase from its last
pass and the check steps recorded after it (`sinceLastPass`, `ending`). A phase that would end
`capped` or `stalled` while dismissals or deferrals await the check answers `check` with a `then`
field naming that ending, and answers the real ending once the check is recorded. The clean head
and the unreviewed range come from the last pass's `head_before` and `head_after`, never from the
check step's: a check recorded after a capped pass would otherwise read clean at HEAD and hide
the fix commits no review has read.

`agtk code-review loop report` (`reviewloop/report.go`) prints the phase's account from the same
state; every ledger or git string in it goes through `mdText`, because the report is posted as a
pull request comment under the owner's account. The decision is `docs/adr/0061-a-capped-phase-still-finishes-its-replies.md`.
