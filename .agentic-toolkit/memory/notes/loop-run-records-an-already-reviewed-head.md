---
name: loop-run-records-an-already-reviewed-head
kind: gotcha
description: loop run must record a result whose AlreadyReviewed is true even though Available is false, or the pass stays open although its review is on the pull request.
anchors:
  - path: source/toolkit/internal/cli/codereview_result.go
    blob: f9e096649073
  - path: source/toolkit/internal/cli/codereview_loop_run.go
    blob: 2956c3fcb756
confidence: verified
---

`reviewRunResult.Available` describes only the panel this run executed
(`source/toolkit/internal/cli/codereview_result.go:41-45`). On a pull request head that already
carries a completed review, no panel runs, so `Available` is false and `AlreadyReviewed` is true
(`:46-50`).

`loop run` therefore treats a run as having no verdict only when both are false
(`source/toolkit/internal/cli/codereview_loop_run.go:180`), and `recordLoopPass` (`:214`) records
either. Testing `Available` alone would leave the pass open: the review is on the pull request and
the ledger never learns it. A run with neither records nothing and spends none of the cap.
