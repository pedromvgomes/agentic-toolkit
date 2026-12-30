---
name: backlog-item-builds-on-an-open-pr-only-with-stack-on
kind: gotcha
description: A backlog item can build on an unmerged predecessor only when the run is given --stack-on; without it an open predecessor still stops the run.
anchors:
  - path: source/toolkit/internal/backlog/stack.go
    blob: 91d6a759f908
  - path: source/toolkit/internal/backlog/closes.go
    blob: 732f313cced0
  - path: source/toolkit/internal/backlog/list.go
    blob: 0bc9ebe9e4d8
  - path: .agentic-toolkit/catalog/skills/implement-backlog-item/SKILL.md
    blob: d4271830438f
  - path: .agentic-toolkit/catalog/skills/implement-backlog-item/references/stacked.md
    blob: a4991b6f3a6a
confidence: verified
---

Without `--stack-on`, `predecessors_done` decides, and done means closed as completed
(`source/toolkit/internal/backlog/list.go:130-133`,
`.agentic-toolkit/catalog/skills/implement-backlog-item/SKILL.md:247`).

With it, `DecideStack` (`source/toolkit/internal/backlog/stack.go:81-126`) also accepts a predecessor
whose pull request is at or below the named one. That pull request is recognised only by a
`feat/backlog-<number>-<slug>` head branch (`stack.go:149-152`), since only write access can push it
while anybody can write a pull request's text.

The base comes from that answer (the named pull request's head, or the landing branch once it has
merged, `stack.go:117-124`), not from the body's `Source:` line, which names where the whole stack
lands (`implement-backlog-item/references/stacked.md:10`).

`ClosesOnStack` (`source/toolkit/internal/backlog/closes.go:46`) counts siblings at or below as closing
with the item, so the last item of a stack gets the Feature's `Closes` line (`closes.go:93-106`).

The local review side is [[local-review-loop-measures-from-the-default-branch]]. A second session on an
item needs it queued again: [[restart-needs-the-item-requeued]].
