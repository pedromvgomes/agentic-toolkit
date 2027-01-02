---
about: "post check still ignores the body; thread suppression bullet not re-checked"
saw:
  - source/toolkit/internal/cli/codereview_post.go
  - source/toolkit/internal/reviewapprove/gate.go
targets: markerless-app-review-is-ignored-by-approval
verdict: unchecked
---

codereview_post.go:154 check() looks at commit id, event, file comments only; gate.go:130,156 filter on ByViewer. The thread.go suppression claim was not re-checked.
