---
about: "chooseScope still compares merge bases against the pull request's current base only"
saw:
  - source/toolkit/internal/cli/codereview_pr.go
targets: delta-re-review-survives-a-retarget
verdict: still-true
---

`chooseScope` is at `source/toolkit/internal/cli/codereview_pr.go:112`; the ancestor check at `:130`
and the merge-base comparison at `:133-135` use `t.pr.BaseSHA`. Read, not run; the marker was not
re-read.
