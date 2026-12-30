---
name: missing-provider-is-unavailable-not-blocked
kind: gotcha
description: A review provider missing from PATH triggers the panel's single-hop fallback (reported Missing) but never sets Blocked; Blocked alone suppresses posting, so the two flags stay separate.
anchors:
  - path: source/toolkit/internal/reviewrun/invoke.go
    blob: 8324f23826e9
  - path: source/toolkit/internal/reviewrun/run.go
    blob: 15b4cbc327ef
  - path: source/toolkit/internal/reviewrun/report.go
    blob: 5c3003e48811
  - path: source/toolkit/internal/cli/codereview_pr.go
    blob: c57a27d7d932
  - path: docs/adr/0015-a-block-tries-the-other-provider-and-never-posts.md
    blob: a361b3b6bdaa
  - path: docs/adr/0021-a-missing-provider-tries-the-fallback-and-still-posts.md
    blob: ed202cfdf51e
confidence: verified
---

`codex: executable file not found in $PATH` is expected on a machine without the codex CLI. A
missing provider does trigger the fallback (ADR 0021) but is never `Blocked`; a bad schema, sandbox
refusal or timeout is neither (ADR 0015).

A run is Missing only when the error arose before anything started: `build` wraps `agentic.New`'s
`ErrProviderUnavailable` in `errMissingProvider` (`invoke.go:61-88`), and every error from
`drv.Ready()` is wrapped the same way (`Invoke`, `:108-117`). The driver wraps timeouts, cancellations and
stream errors in that same sentinel, so `errors.Is(err, agentic.ErrProviderUnavailable)` alone would
misclassify them; errors from `drv.Run` are never wrapped. `classify` (`invoke.go:223`) and
`neverStarted` (`schedule.go:168`) turn the marker into `Missing(...)`; anything else stays
`Unavailable`.

`unansweredCause` (`run.go:487`) answers two questions over the unanswered runs: `reroutable` (all
Blocked or Missing) gates the single-hop fallback in `runWithFallback` (`run.go:416`), and `blocked`
(all Blocked) alone sets `Blocked` on the first review or on the fallback's. A mixed Blocked plus
ordinary failure panel is neither, so it posts visibly.

`Blocked` has consumers a Missing run must not reach:
- `deliverReview` (`cli/codereview_pr.go:1104`, the test at `:1113`): `result.Blocked` means nothing is posted; a missing
  binary posts its no-verdict like any outage.
- `Review.Superseded` (`report.go:289`) counts a Blocked or Missing run on the fallback's origin
  panel as superseded once the twin answers, see [[completeness-reads-superseded-not-unanswered]].
- Rendering names the cause through `Review.FallbackCause` (`report.go:308`).

The Missing `Reason` is the driver's own message (the sentinel's text is empty), so the binary name
and install hint show through.
