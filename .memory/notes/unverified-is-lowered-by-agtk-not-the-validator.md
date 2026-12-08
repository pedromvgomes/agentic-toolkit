---
name: unverified-is-lowered-by-agtk-not-the-validator
kind: invariant
description: The unverified verdict lowers a finding one severity inside agtk and ignores any severity the validator sends, so only RED, AMBER and GREEN reach the review marker.
anchors:
  - path: source/toolkit/internal/reviewrun/finding.go
    blob: 0df536adc80a
  - path: source/toolkit/internal/reviewrun/run.go
    blob: d1aa2f3038cb
  - path: source/toolkit/internal/review/selection.go
    blob: 2e669338b522
confidence: suspect
---

`runValidators` in `reviewrun/run.go` records the filed severity (`FiledSeverity`, `:786`) and applies `lowered`
(`finding.go:204`) itself when a validator answers `unverified`; the validator's own severity is overwritten, so a model
cannot choose how far a finding falls. Lowering is a verdict, not a new severity: a filed RED lowered to AMBER still
blocks at the AMBER approval floor, a filed AMBER lowered to GREEN does not. A `security:prompt-injection` finding is
never validated, lowered or dropped, and a validator run that fails leaves its finding standing, marked `NotValidated`.
A posting context always validates: `sel.Validates = m.Panels[sel.Panel].ValidatesIn(ctx)` (`review/selection.go:178`),
so a panel that does not set `validate` is unchecked only on a local run. Only `FiledSeverity`, `lowered` and the
`ValidatesIn` call were located when curating; the remaining claims come from the explorer. See
[[merge-severity-is-order-independent]].
