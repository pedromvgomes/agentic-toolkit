---
name: suppression-requires-a-complete-verdict
kind: invariant
description: A posted review suppresses a re-review only when this installation authored it, its commit and marker head both name the head, and the marker reads verdict=complete; an unparseable marker deliberately counts as no verdict.
anchors:
  - path: source/toolkit/internal/cli/codereview_pr.go
    blob: bcbc8353a562
  - path: source/toolkit/internal/reviewapprove/gate.go
    blob: 8220e692e488
  - path: source/toolkit/internal/reviewrun/marker.go
    blob: 8cfe15777f24
  - path: source/toolkit/internal/githubapp/replies.go
    blob: c3dee4c92cf9
confidence: verified
---

`carriesAVerdictFor` (`source/toolkit/internal/cli/codereview_pr.go:743`) decides whether a
pull request run skips the panel. It does not implement the search itself: it asks
`reviewapprove.LastReview` (`source/toolkit/internal/reviewapprove/gate.go:123`) and returns
`found && marker.Complete`. `LastReview` keeps the *newest* review satisfying all of:
`ByViewer`, `CommitSHA == head`, a body `reviewrun.ParseReviewMarker` accepts, and
`marker.Head == head` (`gate.go:128-137`). Every clause carries: an older complete review must
not speak for a newer forced run that failed, or suppression would refuse the re-review while
approval refuses the head.

Head SHA alone is not enough. A run where every reviewer failed still posts a review, so the
failure is visible, and that review is a record that **nothing looked at the change**. Counting it
as "this head is reviewed" leaves the pull request displaying a review nobody performed, with the
marker recording the failure being the very thing that blocks the re-run that would fix it
(`codereview_pr.go:724-730`). Only `--force` gets past a complete verdict: the gate is
`!flags.dryRun && !flags.force && reviewsErr == nil && carriesAVerdictFor(...)`
(`codereview_pr.go:942`), and the message that tells a caller so is at `codereview_pr.go:756`.

The base is no part of the key: `ReviewMarker` records `Head`, `Since`, `Complete` and `Findings`
(`source/toolkit/internal/reviewrun/marker.go:114-126`), so a pull request retargeted at the same
head still reads as reviewed. For a retarget followed by a push see
[[delta-re-review-survives-a-retarget]].

Two deliberate readings, both erring toward re-reviewing:

- A review whose body carries **no parseable marker** counts as no verdict, which `LastReview`
  delivers by finding none. Being wrong costs one panel re-run; the other direction costs a
  pull request that looks reviewed and is not (`codereview_pr.go:738-742`).
- Only `ByViewer` reviews count. Anyone who can review a pull request can type the characters
  that open a marker, so a marker is believed from one account and read as prose from all
  others: see the `ByViewer` comment on `SubmittedReview`,
  `source/toolkit/internal/githubapp/replies.go:389-392`.

`ReviewMarker.Complete` is rendered as `verdict=complete|incomplete`
(`source/toolkit/internal/reviewrun/marker.go:143-152`) and read back in the same file
(`:245-254`), because a format written in one place and parsed in another drifts silently, and here
the drift shows up as a gate nobody can pass. See
[[markerless-app-review-is-ignored-by-approval]].
