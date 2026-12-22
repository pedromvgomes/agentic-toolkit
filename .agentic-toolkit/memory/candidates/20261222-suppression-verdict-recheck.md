---
about: "suppression still needs a ByViewer, head-matching, complete marker"
saw:
  - source/toolkit/internal/reviewapprove/gate.go
  - source/toolkit/internal/cli/codereview_pr.go
targets: suppression-requires-a-complete-verdict
verdict: still-true
---

`LastReview` is at `gate.go:119`; `carriesAVerdictFor` calls it at `codereview_pr.go:708`.
