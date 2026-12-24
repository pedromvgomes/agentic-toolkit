---
name: ledger-state-reads-the-last-pass
kind: invariant
description: Ledger.state() derives the phase from its last pass plus the Dismissal checks after it, never from the check step alone, so a check recorded after a capped pass cannot make unreviewed fix commits read clean.
anchors:
  - path: source/toolkit/internal/reviewloop/state.go
    blob: 92dcb8af2eea
  - path: source/toolkit/internal/reviewloop/report.go
    blob: 0aae3a35c303
  - path: docs/adr/0061-a-capped-phase-still-finishes-its-replies.md
    blob: 9fa6b1c86ee9
confidence: verified
---

`Ledger.state()` (`source/toolkit/internal/reviewloop/state.go:64`) reads the phase from
`sinceLastPass` (`:259`) and `ending` (`:281`). The unreviewed range starts at the last pass's
`head_before` (`:297`) and ends at HEAD, and the clean head is that pass's `head_after` (`:123`).
A check reviews nothing: taking either value from the check step would read clean at HEAD and hide
the fix commits no review has read.

A phase that would end `capped` or `stalled` while dismissals or deferrals await the check answers
`check` with a `then` field naming that ending (`:105-114`), and answers the real ending once the
check is recorded. Code that treats `check` as "not finished yet, may still be clean" is wrong when
`then` is present. The decision is ADR 0061.

`loop report` prints the same state as a comment posted on the pull request, so ledger prose goes
through `mdText` (`source/toolkit/internal/reviewloop/report.go:608`); a new field needs it too.
See [[commit-after-a-clean-pass-reopens-the-phase]].
