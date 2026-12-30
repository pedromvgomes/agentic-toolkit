---
name: state-change-never-applies-queued
kind: rationale
description: agtk backlog state removes agtk:queued first, adds the target next, and removes the other session labels only once the target is on; it never applies agtk:queued.
anchors:
  - path: source/toolkit/internal/backlog/state.go
    blob: 84955b07970b
  - path: source/toolkit/internal/githubapp/labels.go
    blob: 10e2be14f438
  - path: source/toolkit/internal/cli/backlog_state.go
    blob: 34b4484f0296
  - path: docs/adr/0034-a-retired-label-is-deleted-only-by-a-person.md
    blob: 8321311d51a4
confidence: verified
---

`SetState` (`source/toolkit/internal/backlog/state.go:89`) writes one label per call, in an order that matters:

1. It removes `agtk:queued` (`:114`), because an item left queued while a session works on it is dispatched again.
2. It adds the target (`:115-123`).
3. Only when the item is in the target state does it remove `agtk:in-progress` and `agtk:in-review`; a move to
   in-review or a stop label also removes `agtk:built`, and a pickup also `agtk:blocked`, `agtk:built`, `agtk:failed`
   and `agtk:needs-human` (`:124-137`).

So a target that cannot be added leaves the other labels on: a detailed item with no state label reads as ready to
queue (`:83-88`). A failed removal is recorded and the next write is still attempted.

`agtk:queued` is refused as a target in any case (`:91`), and `LabelClient.AddLabelToIssue` refuses it again before
sending (`source/toolkit/internal/githubapp/labels.go:156`). `RemoveLabelFromIssue` treats a 404 as success (`:184`).
`StillQueued` and `NoStateLabel` in the result are what the command prints loudly on stderr
(`source/toolkit/internal/cli/backlog_state.go:172-180`). `TestALabelClientWritesLabelsAndNothingElse`
(`source/toolkit/internal/cli/tests/credential_surface_test.go:723`) pins the five `LabelClient` methods. See
[[queued-label-name-is-duplicated-in-githubapp]].
