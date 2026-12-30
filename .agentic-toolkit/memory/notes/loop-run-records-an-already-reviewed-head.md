---
name: loop-run-records-an-already-reviewed-head
kind: gotcha
description: loop run must record a result whose AlreadyReviewed is true even though Available is false, or the pass stays open although its review is on the pull request.
anchors:
  - path: source/toolkit/internal/cli/codereview_result.go
    blob: 1d8f55eca047
  - path: source/toolkit/internal/cli/codereview_loop_run.go
    blob: e8517262b527
confidence: verified
---

`reviewRunResult.Available` describes only the panel this run executed
(`source/toolkit/internal/cli/codereview_result.go:51-55`). On a pull request head that already
carries a completed review, no panel runs, so `Available` is false and `AlreadyReviewed` is true
(`:56-60`).

`loop run` therefore treats a run as having no verdict only when both are false
(`source/toolkit/internal/cli/codereview_loop_run.go:236`), and `recordLoopPass` (`:272`) records
either. Testing `Available` alone would leave the pass open: the review is on the pull request and
the ledger never learns it. A run with neither records nothing and spends none of the cap.
