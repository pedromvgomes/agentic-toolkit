---
name: local-review-loop-measures-from-the-default-branch
kind: gotcha
description: "A local review of a stacked branch also reads the parent's commits unless --base and --rules-base are passed: nothing detects the stack locally, and only a caller that knows it passes them."
anchors:
  - path: source/toolkit/internal/cli/codereview_loop_run.go
    blob: e8517262b527
  - path: source/toolkit/internal/cli/codereview.go
    blob: ac98471b0865
  - path: source/toolkit/internal/review/git.go
    blob: f7e45588ee01
  - path: .agentic-toolkit/catalog/skills/review-implementation/SKILL.md
    blob: c8c1448c3648
  - path: .agentic-toolkit/catalog/skills/implement-backlog-item/references/stacked.md
    blob: a4991b6f3a6a
  - path: .agentic-toolkit/catalog/agents/wrap-session-reviewer/AGENT.md
    blob: ba3490de6563
confidence: verified
---

With no `--base`, the CLI calls `review.DetectBase`
(`source/toolkit/internal/cli/codereview.go:174`, `source/toolkit/internal/review/git.go:322`). With no
`--rules-base` there is no separate rules base (`codereview.go:189-192`). So a stacked branch is
measured from the default branch, silently.

`agtk code-review loop run --local` takes both flags, and hands the first pass whatever they named
(`source/toolkit/internal/cli/codereview_loop_run.go:311-313`). Once the ledger holds a base,
`refuseRecordedBases` (`:157`) refuses the flag. `--pr` refuses both (`:107`).

Who passes them:

- `review-implementation` takes both from its caller, for pass 1
  (`.agentic-toolkit/catalog/skills/review-implementation/SKILL.md:43-45`, `:96-97`).
- `implement-backlog-item` passes them in a stacked run while `$base` is not `$source`
  (`.agentic-toolkit/catalog/skills/implement-backlog-item/references/stacked.md:236`).
- `wrap-session-reviewer` takes an optional `base`, and otherwise measures from the default branch
  (`.agentic-toolkit/catalog/agents/wrap-session-reviewer/AGENT.md:25`, `:41`). It takes no rules base.

How an item comes to be stacked is [[backlog-item-builds-on-an-open-pr-only-with-stack-on]].
