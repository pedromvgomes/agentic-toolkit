---
name: local-review-loop-measures-from-the-default-branch
kind: gotcha
description: "On a branch stacked on another unmerged branch, a local review also reads the parent's commits unless --base and --rules-base are passed: nothing detects the stack locally, and implement-backlog-item passes neither."
anchors:
  - path: source/toolkit/internal/cli/codereview_loop_run.go
    blob: e8517262b527
  - path: source/toolkit/internal/cli/codereview.go
    blob: ac98471b0865
  - path: source/toolkit/internal/review/git.go
    blob: fdd731d68717
  - path: .agentic-toolkit/catalog/skills/review-implementation/SKILL.md
    blob: 4eb00493670f
  - path: .agentic-toolkit/catalog/skills/implement-backlog-item/SKILL.md
    blob: 259851f50389
  - path: .agentic-toolkit/catalog/agents/wrap-session-reviewer/AGENT.md
    blob: 539958f63c0c
confidence: verified
---

With no `--base`, `resolveTarget` calls `review.DetectBase`
(`source/toolkit/internal/cli/codereview.go:172-176`), which tries `origin/HEAD` first
(`source/toolkit/internal/review/git.go:319`). With no `--rules-base` there is no separate rules base
(`codereview.go:189-192`). So a stacked branch is measured from the default branch, silently.

`agtk code-review loop run --local` takes both flags, and hands the first pass whatever they named,
empty included (`source/toolkit/internal/cli/codereview_loop_run.go:306-311`). Name them on every run
until the first pass is recorded; after that `refuseRecordedBases` (`:157-184`) makes a flag whose base
the ledger holds a usage error. `--pr` refuses both (`:107-109`).

Who passes them:

- `review-implementation` takes both or neither from its caller, for pass 1
  (`.agentic-toolkit/catalog/skills/review-implementation/SKILL.md:43-45`, `:96-98`).
- `implement-backlog-item` invokes it without naming either
  (`.agentic-toolkit/catalog/skills/implement-backlog-item/SKILL.md:505-507`).
- `wrap-session-reviewer` has no such input: its merge base is always against the default branch
  (`.agentic-toolkit/catalog/agents/wrap-session-reviewer/AGENT.md:39-45`).

The rest of the flow's assumptions are in [[backlog-flow-builds-only-on-merged-predecessors]].
