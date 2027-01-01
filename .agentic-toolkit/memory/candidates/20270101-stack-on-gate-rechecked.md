---
about: "--stack-on still gates building on an open predecessor; the list code lives in the library module"
saw:
  - source/toolkit/internal/backlog/stack.go
  - source/agentic-toolkit/backlog/list.go
targets: backlog-item-builds-on-an-open-pr-only-with-stack-on
verdict: still-true
---

`DecideStack` is at `source/toolkit/internal/backlog/stack.go:98`, `decision.Base` on merge at
`:140`, `itemBranchRE` at `:169`. `predecessors_done` and `Done` are in
`source/agentic-toolkit/backlog/list.go:101-140`. The note's `closes.go` claims were not checked.
