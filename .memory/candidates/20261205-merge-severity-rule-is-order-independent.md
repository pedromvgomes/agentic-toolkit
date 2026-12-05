---
about: "A judge merge raises the survivor's severity only where the judge could not have set it, and the result must not depend on the order the judge lists merges in"
saw:
  - source/toolkit/internal/reviewrun/finding.go
  - source/toolkit/internal/reviewrun/pipeline_test.go
---

`Finding.absorb` in `finding.go` lends the merged finding's severity to the survivor in two cases only: the merged finding is unverified (its severity is a floor), or it is confirmed (upheld or downgraded) and the survivor is unverified, whose severity the judge is not allowed to set. Every other merge keeps the severity the judge gave the survivor. `confirmedAt` remembers that a survivor which started unverified has taken in a confirmed finding, so a second confirmed merge is still judged against the starting state; without it an AMBER upheld finding could end GREEN or AMBER by merge order. The ties between confirmed findings break by `outranks`. The tests in `pipeline_test.go` that name merge order and the judge's demotion pin both directions.
