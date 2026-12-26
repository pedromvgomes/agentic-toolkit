---
name: local-review-loop-measures-from-the-default-branch
kind: gotcha
description: "On a branch stacked on another unmerged branch, the local review loop's first pass also reviews the parent's commits: it measures from the default branch and loop run has no --base."
anchors:
  - path: source/toolkit/internal/cli/codereview_loop_run.go
    blob: 2ee1b298691f
  - path: source/toolkit/internal/cli/codereview.go
    blob: c4ba32aeae0d
  - path: source/toolkit/internal/review/git.go
    blob: fdd731d68717
  - path: .agentic-toolkit/catalog/skills/review-implementation/SKILL.md
    blob: a3c835d25804
  - path: .agentic-toolkit/catalog/agents/wrap-session-reviewer/AGENT.md
    blob: 539958f63c0c
confidence: verified
---

`agtk code-review loop run` takes only `--local`, `--pr`, `--panel` and `--json`
(`source/toolkit/internal/cli/codereview_loop_run.go:75-83`). On the first local pass `loopRunTarget`
leaves the base empty (`:247-250`), so `resolveTarget` calls `review.DetectBase`
(`source/toolkit/internal/cli/codereview.go:164-165`), which tries `origin/HEAD` first
(`source/toolkit/internal/review/git.go:319`).

Two neighbours make the same assumption:

- `review-implementation` runs pass 1 over the whole branch and names `--base` only from pass 2
  (`.agentic-toolkit/catalog/skills/review-implementation/SKILL.md:88-92`).
- `wrap-session-reviewer` takes its merge base against the default branch
  (`.agentic-toolkit/catalog/agents/wrap-session-reviewer/AGENT.md:39-42`).

ADR 0069 (`docs/adr/0069-a-feature-is-one-stack-whose-items-open-in-turn.md:26-28`) decides that a
stacked review compares with the pull request below; as of this note the code does not. See
[[backlog-flow-builds-only-on-merged-predecessors]].
