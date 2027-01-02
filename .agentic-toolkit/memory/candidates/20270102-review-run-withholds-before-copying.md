---
about: "A panel review withholds the GitHub tokens before it copies the code under review"
saw:
  - source/toolkit/internal/reviewrun/run.go
---

`reviewrun.Run` calls `provider.WithholdCredentials` before `prepareMaterial` (`reviewrun/run.go:395-396`),
which builds the review root. `Assess` copies first and withholds after (`reviewrun/assess.go`), since git
in a partial clone fetches missing blobs while copying and a credential helper may read `GH_TOKEN`. By
reading the code, a review in such a clone would fail there. Not reproduced.
