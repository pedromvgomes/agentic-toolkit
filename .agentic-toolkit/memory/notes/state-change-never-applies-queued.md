---
name: state-change-never-applies-queued
kind: rationale
description: agtk backlog state removes the session labels first, one call each, and never applies agtk:queued, so a missing label cannot leave an item queued the way one combined gh issue edit could.
anchors:
  - path: source/toolkit/internal/backlog/state.go
    blob: b74036774595
  - path: source/toolkit/internal/githubapp/labels.go
    blob: 10e2be14f438
  - path: source/toolkit/internal/cli/backlog_state.go
    blob: c0a3709b7213
  - path: docs/adr/0034-a-retired-label-is-deleted-only-by-a-person.md
    blob: 8321311d51a4
confidence: verified
---

`SetState` (`backlog/state.go:76`) removes `agtk:queued`, `agtk:in-progress` and `agtk:in-review` in that order, each in
a call of its own and each attempted whatever the others did, and only then adds the target. It refuses `agtk:queued`
as a target in any case, and `LabelClient.AddLabelToIssue` refuses it again before sending. `RemoveLabelFromIssue`
treats a 404 as success. `StillQueued` and `NoStateLabel` in the result are what the command prints loudly on stderr.
`TestALabelClientWritesLabelsAndNothingElse` pins the five `LabelClient` methods. See
[[queued-label-name-is-duplicated-in-githubapp]].
