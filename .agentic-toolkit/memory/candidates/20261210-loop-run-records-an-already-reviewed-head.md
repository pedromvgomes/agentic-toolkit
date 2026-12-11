---
about: "loop run must record a result whose AlreadyReviewed is true even though Available is false"
saw:
  - source/toolkit/internal/cli/codereview_result.go
  - source/toolkit/internal/cli/codereview_loop_run.go
---

`reviewRunResult.Available` describes only the panel this run executed (`codereview_result.go`). On a pull request head that already carries a review that reached a verdict the engine runs no panel, so `Available` is false and `AlreadyReviewed` is true. `loop run` records `open.reviewed` when `Available || AlreadyReviewed` (`codereview_loop_run.go`, the check before `RecordReview`). Recording on `Available` alone leaves the pass open for ever: the review is on the pull request, the ledger never learns it, and the next `loop run` is refused as a repeat or runs a second review. A run that reaches no verdict (neither field true) records nothing and spends none of the cap, because the cap counts recorded steps.
