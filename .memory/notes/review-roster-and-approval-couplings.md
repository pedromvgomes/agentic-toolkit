---
name: review-roster-and-approval-couplings
kind: gotcha
description: Changing the default review roster or dropping thread bookkeeping touches pinned tests, eight goldens, ADR 0018/0019/0037/0043 and the approve gate's false-positive line.
anchors:
  - path: source/toolkit/internal/review/default.yaml
    blob: 8c6d0a6eb0c1
  - path: source/toolkit/internal/review/tests/builtin_test.go
    blob: 374531bd79fe
  - path: source/toolkit/internal/reviewapprove/falsepositive.go
    blob: c4a5f3e8add5
  - path: definitions/skills/pr-review-resolver/SKILL.md
    blob: 7422c37fdd2a
  - path: docs/adr/0037-reviewers-attack-and-the-validator-carries-the-burden-of-proof.md
    blob: 2dd8e6f4a2c6
confidence: suspect
---

The default panels live in `review/default.yaml` (quick/focused/standard/deep plus -codex twins, each with an attacker
solo and `validate: true`), not in `stacks/default.yaml`, which only lists skills. Pinned to it: `review/tests/builtin_test.go`
(panel costs 2/3/3/7, exactly one solo attacker per panel, provider match), `review/tests/selection_test.go`, eight
goldens under `cli/tests/testdata/golden/code-review/` (rewrite with `-update-golden`), `cli/codereview_*_test.go` and
`reviewpost/tests`. ADR 0037 is superseded in part by 0043 and says built-in panels validate and run one attacker; 0043
does not say it supersedes. The approve gate still reads `agtk: false positive` (`Marking`,
`reviewapprove/falsepositive.go:23`; `pr-review-resolver/SKILL.md:187-192`) and ADR 0018/0019 require resolved threads
plus ByViewer markers for carried findings; dismissals kept as run state satisfy neither. ADR 0043 was not present in the `main` checkout when curated (it belongs to the review-flow branch), so it is not anchored. Found by reading; the costs,
golden count and ADR statements were not re-verified when curating.
