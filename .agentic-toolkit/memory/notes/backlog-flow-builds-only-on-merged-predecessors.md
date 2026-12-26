---
name: backlog-flow-builds-only-on-merged-predecessors
kind: gotcha
description: "The backlog flow cannot stack items yet: an open pull request leaves the next item blocked, an item's Source: may not name an earlier item's branch, and the Feature's Closes line is added only for its last open item."
anchors:
  - path: source/toolkit/internal/backlog/list.go
    blob: 0bc9ebe9e4d8
  - path: source/toolkit/internal/backlog/closes.go
    blob: db339480ff7b
  - path: .agentic-toolkit/catalog/skills/implement-backlog-item/SKILL.md
    blob: 259851f50389
  - path: .agentic-toolkit/catalog/skills/detail-backlog-item/SKILL.md
    blob: 015448c8480f
  - path: docs/adr/0069-a-feature-is-one-stack-whose-items-open-in-turn.md
    blob: 3fb7447fc8ca
confidence: verified
---

ADR 0069 decides that a Feature's pull requests form one stack. The code and skills it amends still
assume each item merges before the next starts. What has to change together:

- **Done-ness.** `done` is closed as completed (`source/toolkit/internal/backlog/list.go:132-134`), and
  `implement-backlog-item` stops when `predecessors_done` is false
  (`.agentic-toolkit/catalog/skills/implement-backlog-item/SKILL.md:236`).
- **The base.** The branch and the pull request's base come from the body's `Source:` line only
  (`implement-backlog-item/SKILL.md:263-268`), and `detail-backlog-item` forbids it to name an earlier
  slice's branch (`.agentic-toolkit/catalog/skills/detail-backlog-item/SKILL.md:145-146`).
- **Closing the Feature.** `onlyOpenChild` (`source/toolkit/internal/backlog/closes.go:71`) adds the
  Feature only when the item is its sole open sub-issue, which never holds while lower pull requests
  in the stack are open. Each item's own `Closes` line is unaffected.
- **Staleness.** A direct dependent is flagged `agtk:needs-info` only when the finished work contradicts
  what it rests on (`implement-backlog-item/SKILL.md:670-684`), and it then has to be detailed again
  before it can start (`:695-697`).

The review side is [[local-review-loop-measures-from-the-default-branch]]. A second session on an
item needs it queued again: [[restart-needs-the-item-requeued]].
