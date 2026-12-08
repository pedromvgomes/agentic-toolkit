---
name: posted-review-body-is-size-bounded-by-tiers
kind: invariant
description: The posted review body is rendered under shrinking cap tiers and then a reduced body, because GitHub refuses a body past 65,536 characters and a refused body loses the whole review, marker included.
anchors:
  - path: source/toolkit/internal/reviewpost/body.go
    blob: b50d5fddbf68
  - path: source/toolkit/internal/reviewpost/tests/payload_test.go
    blob: 524cbb4a8fb0
confidence: suspect
---

`Body` in `reviewpost/body.go:31` renders with each entry of `capTiers` until the result is at most `bodyLimit`
(60,000, counted in runes via `utf8.RuneCountInString`, `:32`), then falls back to `reducedBody` (`:36`, `:39`), which
is meant to keep every fixed-size notice and record the longest prefix of findings that fits, prompt-injection findings
first. A finding left out makes the marker incomplete, so approval stays closed and a head never reads as clean; the
marker has no field for an omitted count. Model- or provider-written text is clipped, flattened to one line and
neutralised when cut, so a cut cannot leave a code fence or `<details>` open. Evidence stays byte for byte (ADR 0008),
so the number of unattachable findings shown is what is capped. `TestABodyStaysWithinGitHubsLimit…` in
`reviewpost/tests/payload_test.go` is the executable statement of the bound; a new list added to the body without a cap
re-opens it. Only the tier loop and `reducedBody` fallback were read when curating; the notice list and prefix rule
were taken from the explorer. See also [[review-bodies-have-their-own-page-size]].
