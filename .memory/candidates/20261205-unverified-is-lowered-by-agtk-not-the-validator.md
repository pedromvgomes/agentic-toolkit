---
about: "The unverified verdict lowers a finding one severity inside agtk (GREEN stays GREEN) and ignores any severity the validator sends with it, so only RED, AMBER and GREEN reach the review marker"
saw:
  - source/toolkit/internal/reviewrun/finding.go
  - source/toolkit/internal/reviewrun/run.go
  - source/toolkit/internal/review/selection.go
---

`runValidators` in `run.go` records the filed severity in `FiledSeverity` and applies `lowered` (`finding.go`) itself when a validator answers `unverified`; the validator's own severity is overwritten, so a model cannot choose how far a finding falls. Lowering is a verdict, not a new severity: a filed RED lowered to AMBER still blocks at the AMBER approval floor and a filed AMBER lowered to GREEN does not. A `security:prompt-injection` finding is never validated, lowered or dropped, and a validator run that fails leaves its finding standing, marked `NotValidated`. A posting context always validates (`sel.Validates = ctx.Posts() || …` in `review/selection.go`), so a panel that does not set `validate` is unchecked only on a local run.
