---
name: ledger-state-reads-the-last-pass
kind: invariant
description: Ledger.state() derives the phase from its last pass plus the Dismissal checks after it, never from the check step alone, so a check recorded after a capped pass cannot make unreviewed fix commits read clean.
anchors:
  - path: source/toolkit/internal/reviewloop/state.go
    blob: ca06f165949e
  - path: source/toolkit/internal/reviewloop/report.go
    blob: eee26ccd369b
  - path: docs/adr/0061-a-capped-phase-still-finishes-its-replies.md
    blob: 9fa6b1c86ee9
confidence: verified
---

`Ledger.state()` (`source/toolkit/internal/reviewloop/state.go:223`) reads the phase from
`sinceLastPass` (`:455`) and `ending` (`:477`). The unreviewed range starts at the last pass's
`head_before` (`:496`) and ends at HEAD, and the clean head is that pass's `head_after` (`:285`).
A check reviews nothing: taking either value from the check step would read clean at HEAD and hide
the fix commits no review has read.

A phase that would end `capped` or `stalled` while dismissals or deferrals await the check answers
`check` with a `then` field naming that ending (`:267-277`), and answers the real ending once the
check is recorded. Code that treats `check` as "not finished yet, may still be clean" is wrong when
`then` is present. The decision is ADR 0061.

`loop report` prints the same state as a comment posted on the pull request, so ledger prose goes
through `mdText` (`source/toolkit/internal/reviewloop/report.go:745`); a new field needs it too.
See [[commit-after-a-clean-pass-reopens-the-phase]].
