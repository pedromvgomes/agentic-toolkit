---
name: unverified-is-lowered-by-agtk-not-the-validator
kind: invariant
description: The unverified verdict lowers a finding one severity inside agtk and ignores any severity the validator sends; built-in panels set validate false, so only custom manifests reach the validator.
anchors:
  - path: source/toolkit/internal/reviewrun/finding.go
    blob: 0df536adc80a
  - path: source/toolkit/internal/reviewrun/run.go
    blob: d1aa2f3038cb
  - path: source/toolkit/internal/review/selection.go
    blob: 2e669338b522
  - path: source/toolkit/internal/review/manifest.go
    blob: 7d16ff26607a
  - path: source/toolkit/internal/review/default.yaml
    blob: 5e0b49d04c76
confidence: verified
---

`runValidators` in `reviewrun/run.go` records `FiledSeverity` then `Severity = lowered(...)` (`run.go:786-787`), and
overwrites `v.Severity` (`:788`); `lowered` is `reviewrun/finding.go:204`, `FiledSeverity` is declared at `:62`. A model
cannot choose how far a finding falls. `VerdictDowngraded` severity is applied by agtk too (`run.go:775-780`). Lowering is a
verdict: a filed RED lowered to AMBER still blocks at the AMBER floor, AMBER lowered to GREEN does not. A
`security:prompt-injection` finding is skipped before the validator (`run.go:741-748`, `finding.go:140`). An unanswered
validator run leaves the finding standing with `NotValidated = true` (`run.go:769-772`).

Whether validation runs: `Panel.ValidatesIn(ctx)` (`review/manifest.go:299`) honours an explicit `validate` in every
context (true everywhere, false nowhere); unset validates only where `ctx.Posts()`. `review/selection.go:178` sets
`sel.Validates` from it. Every built-in panel sets `validate: false` (`review/default.yaml`), so built-in PR findings are
never validated. A custom manifest that posts and may validate needs a validator: `review/parse.go:198` rejects it
otherwise. The run needs both: `run.go:219` and `:513` use `sel.Validates && validator != nil`.
See [[merge-severity-is-order-independent]].
