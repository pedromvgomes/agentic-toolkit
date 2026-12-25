---
about: "a new session cannot resume an in-progress or in-review backlog item until it is queued again"
saw:
  - source/toolkit/internal/backlog/verify.go
  - .agentic-toolkit/catalog/skills/implement-backlog-item/SKILL.md
---

`Verify` in `backlog/verify.go` refuses `not-queued` for an item without `agtk:queued`, with or without `--sha256`.
The pickup in step 3 of `implement-backlog-item` removes that label, and step 2 runs verify before step 4 reads the
progress comment. So the restart path in `references/restart.md` is reachable only after a person or the Factory
re-applies `agtk:queued`.
