---
name: state-change-never-applies-queued
kind: rationale
description: agtk backlog state removes agtk:queued first, adds the target next, and removes the other session labels only once the target is on; it never applies agtk:queued.
anchors:
  - path: source/toolkit/internal/backlog/state.go
    blob: 9e6b098c9c3b
  - path: source/toolkit/internal/githubapp/labels.go
    blob: 10e2be14f438
  - path: source/toolkit/internal/cli/backlog_state.go
    blob: 0b186bfe7f3d
  - path: docs/adr/0034-a-retired-label-is-deleted-only-by-a-person.md
    blob: 8321311d51a4
confidence: verified
---

`SetState` (`source/toolkit/internal/backlog/state.go:85`) writes one label per call, in an order that matters:

1. It removes `agtk:queued` (`:110`), because an item left queued while a session works on it is dispatched again.
2. It adds the target (`:111-119`).
3. Only when the item is in the target state does it remove `agtk:in-progress` and `agtk:in-review`, and on a pickup
   also `agtk:blocked`, `agtk:failed` and `agtk:needs-human` (`:120-129`).

So a target that cannot be added leaves the other labels on: a detailed item with no state label reads as ready to
queue (`:79-84`). A failed removal is recorded and the next write is still attempted.

`agtk:queued` is refused as a target in any case (`:87`), and `LabelClient.AddLabelToIssue` refuses it again before
sending (`source/toolkit/internal/githubapp/labels.go:156`). `RemoveLabelFromIssue` treats a 404 as success (`:184`).
`StillQueued` and `NoStateLabel` in the result are what the command prints loudly on stderr
(`source/toolkit/internal/cli/backlog_state.go:129-134`). `TestALabelClientWritesLabelsAndNothingElse`
(`source/toolkit/internal/cli/tests/credential_surface_test.go:719`) pins the five `LabelClient` methods. See
[[queued-label-name-is-duplicated-in-githubapp]].
