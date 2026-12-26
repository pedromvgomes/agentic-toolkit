---
name: delta-re-review-survives-a-retarget
kind: gotcha
description: After a stacked pull request is retargeted to main with its parent unmerged and then pushed to, the delta re-review reads only the new commits, so the parent's commits now in the diff go unread.
anchors:
  - path: source/toolkit/internal/cli/codereview_pr.go
    blob: 7939813b0942
  - path: source/toolkit/internal/reviewrun/marker.go
    blob: 8cfe15777f24
confidence: suspect
---

Read from the code, never run, hence `suspect`.

`chooseScope` (`source/toolkit/internal/cli/codereview_pr.go:110`) narrows a re-review to
`since..head` when merge-base(base, since) equals merge-base(base, head) (`:131-134`). Both use the
pull request's *current* base, and the marker holds no record of the base the earlier review used
(`source/toolkit/internal/reviewrun/marker.go:114-126`), so a base change cannot be noticed.

Child stacked on an unmerged parent, reviewed against the parent, then retargeted to main and
pushed: both merge bases are the parent's fork point, so the check passes. The parent's commits are
now part of the pull request's diff and the delta skips them. The rules base check (`:135-140`) does
not help: a pull request whose base is the branch its stack lands on has no rules base (`:736-738`).
`--full` reads everything (`:111-113`).

With no push after the retarget the review is skipped altogether: see
[[suppression-requires-a-complete-verdict]]. The same gap for the rules rather than the diff is
[[review-marker-does-not-record-the-rules-base]].
