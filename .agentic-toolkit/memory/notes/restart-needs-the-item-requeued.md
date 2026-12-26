---
name: restart-needs-the-item-requeued
kind: gotcha
description: A new session cannot resume an in-progress or in-review backlog item until agtk:queued is applied again, because pickup removes that label and verify refuses an item without it.
anchors:
  - path: source/toolkit/internal/backlog/verify.go
    blob: 810a75f23c6c
  - path: .agentic-toolkit/catalog/skills/implement-backlog-item/SKILL.md
    blob: 259851f50389
confidence: verified
---

`Verify` refuses `not-queued` for an item without `agtk:queued`
(`source/toolkit/internal/backlog/verify.go:164-165`), before the `--sha256` path is reached, so the
hash does not help. The pickup in step 3 of `implement-backlog-item` removes that label
(`.agentic-toolkit/catalog/skills/implement-backlog-item/SKILL.md:240-249`), and step 2 runs verify
before step 4 reads the progress comment (`:173-190`, `:280-330`).

So the restart path in the skill's `references/restart.md` is reachable only after a person or the
Factory queues the item again. The skill's remark that a restart on an item already
`agtk:in-progress` changes nothing (`SKILL.md:251`) is about the label write, not about verify.
