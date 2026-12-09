---
name: review-roster-and-approval-couplings
kind: gotcha
description: Changing the default review roster or dropping thread bookkeeping touches pinned tests, 50 goldens, ADR 0018/0019/0043/0044 and the approve gate's false-positive line.
anchors:
  - path: source/toolkit/internal/review/default.yaml
    blob: 5e0b49d04c76
  - path: source/toolkit/internal/review/tests/builtin_test.go
    blob: b092ab39482d
  - path: source/toolkit/internal/reviewapprove/falsepositive.go
    blob: c4a5f3e8add5
  - path: definitions/skills/pr-review-resolver/SKILL.md
    blob: 7422c37fdd2a
  - path: docs/adr/0043-the-fixer-triages-findings-and-the-reviewer-is-one-run-per-provider.md
    blob: 31d356bf2ea9
  - path: docs/adr/0044-a-panel-may-run-without-a-judge-or-a-validator.md
    blob: 957bf9f5147b
confidence: verified
---

`source/toolkit/internal/review/default.yaml` (not `stacks/default.yaml`, which only lists skills) declares four panels:
`default`, `default-codex`, `secured`, `secured-codex`. Reviewers are `unified` and `security` plus codex twins. No
top-level judge or validator, no `solo`, no `quorum`, `validate: false` on all four. Defaults: worktree -> `default`,
pr -> `default-codex`.

- Costs are 1 (`default*`) and 2 (`secured*`): `TestTheDefaultPanelsAreOrderedByCost`, `review/tests/builtin_test.go:31`.
  `TestTheDefaultReviewHasNoJudgeValidatorOrAttacker` (`:53`) pins no judge/validator/attacker, quorum 1, empty Solo.
- Every panel falls back to its twin on the other provider (`TestEveryDefaultPanelFallsBackToAnotherProvider`, `:87`).
- Codex reviewers use full model ids (`gpt-6.2-sol`) at the Claude twin's tier; the CLI refuses a bare family name on a
  ChatGPT account (`default.yaml` header; test at `:122`).
- Escalation: risk signals and `referencing_files >= 20` pick `secured` (worktree) or `secured-codex` (pr). Size alone
  escalates nothing.
- ADR 0043 opens "Supersedes in part ... 0037"; ADR 0044 covers judge-less panels and the overlap fold.

Other pins: `review/tests/selection_test.go`, `cli/codereview_*_test.go`, `reviewpost/tests` (incl. `judgeless_test.go`),
and 50 goldens under `cli/tests/testdata/golden/code-review/` (rewrite with `-update-golden`).

The approve gate reads `agtk: false positive`: `const Marking` at `reviewapprove/falsepositive.go:23`, used in
`reviewapprove/gate.go:266` and `:343`; `pr-review-resolver/SKILL.md:43` and `:220`. ByViewer bookkeeping:
`reviewapprove/gate.go:125,151,359` require `ByViewer`; `githubapp/client.go:145,163` force it false on token reads
(ADR 0018/0019). Dismissals kept only as run state satisfy neither.
