---
name: posted-review-body-is-size-bounded-by-tiers
kind: invariant
description: The posted review body is rendered under shrinking cap tiers and then a reduced body, because GitHub refuses a body past 65,536 characters and a refused body loses the whole review, marker included.
anchors:
  - path: source/toolkit/internal/reviewpost/body.go
    blob: 9984ee20e3bb
  - path: source/toolkit/internal/reviewpost/tests/payload_test.go
    blob: adf0c643ade7
confidence: verified
---

`Body` in `reviewpost/body.go:35` renders with each entry of `capTiers` (`:239`) until the result is within `bodyLimit`
(60,000, `:170`, counted in runes by `fits`, `:51`), then falls back to `reducedBody` (`:93`), which keeps every
fixed-size notice and records the longest prefix of findings that fits, prompt-injection findings first. The whole
sequence runs first with the reported marker and then without it: that marker goes whole or not at all, and is given up
before the review marker leaves out a finding.

A finding left out sets the marker's `Complete` to false, so approval stays closed and a head never reads as clean. The
bound holds because every model-, provider- or manifest-written piece of the fixed part is clipped; a new list or string
added to the body without a cap re-opens it. The `TestABodyStaysWithinGitHubsLimit…` tests in
`reviewpost/tests/payload_test.go` (from `:585`) are the executable statement of the bound.
See also [[review-bodies-have-their-own-page-size]].
