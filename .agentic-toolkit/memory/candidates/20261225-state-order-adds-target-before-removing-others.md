---
about: "SetState adds the target right after removing agtk:queued, before removing the other session labels"
saw:
  - source/toolkit/internal/backlog/state.go
targets: state-change-never-applies-queued
verdict: now-false
---

`SetState` in `backlog/state.go` calls `remove(LabelQueued)`, then `store.AddLabel(to)`, then removes `sessionLabels[1:]`
(and `supersededAtPickup` on a pickup) only when the item is in the target state. The note says all three session labels
are removed before the target is added. The refusal of `agtk:queued` as a target still holds.
