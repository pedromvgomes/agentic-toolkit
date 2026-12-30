---
name: a-relayed-review-is-not-held-to-the-dispatch-limit
kind: gotcha
description: GitHub refuses a relay dispatch whose inputs pass 65,535 characters; owner questions are split to fit and a relayed review is not.
anchors:
  - path: source/toolkit/internal/relay/relay.go
    blob: 5df97f94f607
  - path: source/toolkit/internal/cli/codereview_ask.go
    blob: 5b0334cc8f24
  - path: source/toolkit/internal/cli/codereview_pr.go
    blob: c57a27d7d932
confidence: verified
---

`Request.Fits` (`source/toolkit/internal/relay/relay.go:101-110`) measures the inputs as sent, JSON
escapes included. Its caller is `asker.batch` (`source/toolkit/internal/cli/codereview_ask.go:289-292`).
The review path (`source/toolkit/internal/cli/codereview_pr.go:1189-1190`) puts the whole payload in one
dispatch without asking, so a review with enough findings is refused, and running it again sends the
same size.

A refusal is reported as `422 inputs are too large`, and one question about a bug with a chain of 23
findings was seen to take about 19,000 characters (neither re-observed by the curator).
