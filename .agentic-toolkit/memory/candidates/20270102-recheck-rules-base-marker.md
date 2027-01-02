---
about: "review marker still records no rules commit; pointers moved"
saw:
  - source/toolkit/internal/cli/codereview_pr.go
  - source/toolkit/internal/reviewrun/marker.go
  - source/agentic-toolkit/github/pulls.go
targets: review-marker-does-not-record-the-rules-base
verdict: still-true
---

`ReviewMarker` (`reviewrun/marker.go:114-126`) holds Head, Since, Complete, Findings only.
`anchorPullRequest` is `codereview_pr.go:712`, `rulesRef` `:156`, `carriesAVerdictFor` `:787`,
`ReviewChain` `reviewapprove/gate.go:180`. `StackBaseRef` is now
`source/agentic-toolkit/github/pulls.go:20-22`. Issue 379 was not read.
