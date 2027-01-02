---
about: "suppression still needs ByViewer; replies.go moved to the library"
saw:
  - source/toolkit/internal/reviewapprove/gate.go
  - source/toolkit/internal/reviewrun/marker.go
  - source/agentic-toolkit/github/replies.go
targets: suppression-requires-a-complete-verdict
verdict: still-true
---

gate.go:130 requires ByViewer and CommitSHA==head; ParseReviewMarker marker.go:192; carriesAVerdictFor codereview_pr.go:787. githubapp/replies.go no longer exists: the reads are source/agentic-toolkit/github/replies.go.
