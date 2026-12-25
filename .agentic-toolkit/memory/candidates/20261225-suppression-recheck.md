---
about: "review reuse still keys on head and complete verdict only, with no base in the marker"
saw:
  - source/toolkit/internal/cli/codereview_pr.go
  - source/toolkit/internal/reviewapprove/gate.go
targets: suppression-requires-a-complete-verdict
verdict: still-true
---

Read `LastReview` (`reviewapprove/gate.go:123-139`) and `carriesAVerdictFor`
(`cli/codereview_pr.go`): ByViewer, commit and marker head equal head, marker complete.
`ReviewMarker` (`reviewrun/marker.go:114-126`) records Head, Since, Complete, Findings; no base.
