---
name: review-roster-and-approval-couplings
kind: gotcha
description: Changing the default review roster or dropping thread bookkeeping touches pinned tests, the code-review goldens, ADR 0018/0019/0043/0044 and the approve gate's false-positive line.
anchors:
  - path: source/toolkit/internal/review/default.yaml
    blob: af2837211093
  - path: source/toolkit/internal/review/tests/builtin_test.go
    blob: 11e3d3a3880f
  - path: source/toolkit/internal/reviewapprove/falsepositive.go
    blob: c4a5f3e8add5
  - path: source/toolkit/internal/reviewapprove/gate.go
    blob: 764c684fa787
  - path: .agentic-toolkit/catalog/skills/pr-review-resolver/SKILL.md
    blob: f5d682873970
  - path: docs/adr/0043-the-fixer-triages-findings-and-the-reviewer-is-one-run-per-provider.md
    blob: a02ef4cd70b7
  - path: docs/adr/0044-a-panel-may-run-without-a-judge-or-a-validator.md
    blob: 6f4a6b4e4e38
confidence: verified
---

`source/toolkit/internal/review/default.yaml` (not the catalog's `stacks/default.yaml`) declares four panels:
`default`, `default-codex`, `secured`, `secured-codex` (`:45-66`). Reviewers are `unified` and `security` plus codex
twins. No judge or validator, `validate: false` on all four. Defaults: worktree -> `default`, pr -> `default-codex`.

- `TestTheDefaultPanelsAreOrderedByCost` (`review/tests/builtin_test.go:31`) and
  `TestTheDefaultReviewHasNoJudgeValidatorOrAttacker` (`:53`) pin the shape.
- Every panel falls back to its twin on the other provider (`TestEveryDefaultPanelFallsBackToAnotherProvider`, `:87`).
- Codex reviewers use full model ids at the Claude twin's tier; the CLI refuses a bare family name on a ChatGPT account
  (`default.yaml:18-25`; `TestEveryDefaultCodexReviewerIsAFullIDAtItsClaudeTwinsTier`, `:122`).
- Escalation: a risk signal picks `secured` (worktree) or `secured-codex` (pr) (`default.yaml:78-89`). Size alone
  escalates nothing.
- ADR 0043 supersedes 0037 in part and is itself amended by ADR 0063; ADR 0044 covers judge-less panels.

Other pins: the goldens under `cli/tests/testdata/golden/code-review/`, and `reviewpost/tests/judgeless_test.go`.

The approve gate reads `agtk: false positive`: `const Marking` at `reviewapprove/falsepositive.go:23`. The skill writes
it as the reply's first line (`pr-review-resolver/SKILL.md:232`, `references/responding.md:48`), so the two must change
together. The gate also requires `ByViewer` (`reviewapprove/gate.go:125,151,359`), which `githubapp/client.go:145,163`
forces false on token reads (ADR 0018/0019). Dismissals kept only as run state satisfy neither.
