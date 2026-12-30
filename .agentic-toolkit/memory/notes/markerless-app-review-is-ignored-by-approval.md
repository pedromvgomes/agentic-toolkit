---
name: markerless-app-review-is-ignored-by-approval
kind: gotcha
description: code-review post accepts a COMMENT review with no review marker, and approval skips it; but a finding thread posted that way suppresses the finding from later reviews, and a marker quoted in its body would be believed.
anchors:
  - path: source/toolkit/internal/cli/codereview_post.go
    blob: 0a3574123d9e
  - path: source/toolkit/internal/reviewapprove/gate.go
    blob: b0f2efb2bfa5
  - path: source/toolkit/internal/reviewrun/marker.go
    blob: 8cfe15777f24
  - path: source/toolkit/internal/reviewrun/thread.go
    blob: b614784003a1
confidence: verified
---

`relayedReview.check` (`source/toolkit/internal/cli/codereview_post.go:154-172`) checks the commit id,
the `COMMENT` event and the file comments' binding. It never looks at the body, and the body is
posted as given (`:105`).

- **Approval ignores it.** `LastReview` and `LastCompleteReview`
  (`source/toolkit/internal/reviewapprove/gate.go:132-135`, `:158-161`) `continue` past a body with no
  parseable marker, so the post neither counts as a review nor supersedes one.
- **A quoted marker is believed.** `ParseReviewMarker` reads raw text and accepts a body holding
  exactly one well-formed marker (`source/toolkit/internal/reviewrun/marker.go:192-213`). In an App
  post that has none of its own, a marker inside quoted text is that one. Neutralise quoted text
  before posting; `code-review post` does not.
- **A hand-posted finding thread suppresses that finding.** `Threads.suppress`
  (`source/toolkit/internal/reviewrun/thread.go:229`) withholds a finding, prompt injection excepted,
  whose fingerprint an open or resolved thread carries. By inference from the code, not a test: such
  a finding is in no review marker, so only the open-thread check (`gate.go:401`, called at `:83`) holds approval on
  it, and resolving the thread with no answer clears it.

See [[suppression-requires-a-complete-verdict]].
