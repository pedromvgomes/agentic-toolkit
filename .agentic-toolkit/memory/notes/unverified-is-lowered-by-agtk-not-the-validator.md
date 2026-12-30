---
name: unverified-is-lowered-by-agtk-not-the-validator
kind: invariant
description: The unverified verdict lowers a finding one severity inside agtk and ignores any severity the validator sends; built-in panels set validate false, so only custom manifests reach the validator.
anchors:
  - path: source/toolkit/internal/reviewrun/finding.go
    blob: 42bc5e815152
  - path: source/toolkit/internal/reviewrun/run.go
    blob: 15b4cbc327ef
  - path: source/toolkit/internal/review/selection.go
    blob: 64293b1a09f9
  - path: source/toolkit/internal/review/manifest.go
    blob: 2f0b77375bc8
  - path: source/toolkit/internal/review/default.yaml
    blob: af2837211093
confidence: verified
---

On `VerdictUnverified`, `runValidators` (`reviewrun/run.go:815`) records `FiledSeverity`, sets
`Severity = lowered(...)` (`reviewrun/finding.go:244`) and overwrites the verdict's own severity with it, so a model
cannot choose how far a finding falls. A `VerdictDowngraded` severity is the validator's, applied by agtk when valid.
A `security:prompt-injection` finding (`Injected`, `finding.go:191`) is skipped before the validator, because a
rejection there would drop it unseen. An unanswered validator run leaves the finding standing with
`NotValidated = true`.

Whether validation runs: `Panel.ValidatesIn(ctx)` (`review/manifest.go:300`) decides per context, and
`review/selection.go:178` sets `sel.Validates` from it. Every built-in panel sets `validate: false`
(`review/default.yaml:43-66`), so built-in PR findings are never validated. A custom manifest that posts and may
validate needs a validator: `review/parse.go:214-226` checks for one. The run needs both: `run.go:304` and `:619` use
`sel.Validates && validator != nil`. See [[merge-severity-is-order-independent]].
