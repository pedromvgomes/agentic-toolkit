---
about: "agtk backlog state removes the session labels first, one call each, and never applies agtk:queued, so a label missing from the repository cannot leave the item queued the way one combined gh issue edit call could"
saw:
  - source/toolkit/internal/backlog/state.go
  - source/toolkit/internal/githubapp/labels.go
  - source/toolkit/internal/cli/backlog_state.go
  - docs/adr/0034-a-retired-label-is-deleted-only-by-a-person.md
---

`SetState` in `backlog/state.go` removes `agtk:queued`, `agtk:in-progress` and `agtk:in-review` in that order, each in a call of its own and each attempted whatever the others did, and only then adds the target. It refuses `agtk:queued` as a target in any case, and `LabelClient.AddLabelToIssue` refuses it again before sending. `RemoveLabelFromIssue` treats a 404 as success. `StillQueued` and `NoStateLabel` in the result are what the command prints loudly on stderr. `TestALabelClientWritesLabelsAndNothingElse` pins the five `LabelClient` methods.
