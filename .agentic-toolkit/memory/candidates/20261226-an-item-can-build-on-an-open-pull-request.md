---
about: "an item can build on an open pull request with --stack-on, so the note backlog-flow-builds-only-on-merged-predecessors is no longer true"
saw:
  - source/toolkit/internal/backlog/stack.go
  - source/toolkit/internal/backlog/closes.go
  - .agentic-toolkit/catalog/skills/implement-backlog-item/references/stacked.md
---

`DecideStack` (`source/toolkit/internal/backlog/stack.go`) accepts a predecessor that is completed or whose
pull request, recognised by a `feat/backlog-<number>-` branch in this repository, is at or below the named one.
The base comes from that answer, not from the body's `Source:` line (`references/stacked.md`, step 3).
`ClosesOnStack` (`closes.go`) counts siblings in the stack at or below as closing with the item, so the
Feature's `Closes` line is added for the last item of a stack. Without `--stack-on` the note still describes
the run.
