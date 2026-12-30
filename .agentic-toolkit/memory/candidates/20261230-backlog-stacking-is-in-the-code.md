---
about: "the Go code supports building on an unmerged predecessor: DecideStack and ClosesOnStack exist"
saw:
  - source/toolkit/internal/backlog/stack.go
  - source/toolkit/internal/backlog/closes.go
  - source/toolkit/internal/cli/backlog_state.go
targets: backlog-flow-builds-only-on-merged-predecessors
verdict: now-false
---

`stack.go:81` DecideStack accepts a predecessor whose pull request is at or below --stack-on;
`closes.go:46` ClosesOnStack adds the Feature when open siblings are held below. `done` is still
closed-as-completed (`list.go:132-134`). The note's skill-text bullets were not re-checked.
