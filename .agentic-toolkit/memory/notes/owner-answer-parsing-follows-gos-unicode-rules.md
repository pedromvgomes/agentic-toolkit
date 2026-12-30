---
name: owner-answer-parsing-follows-gos-unicode-rules
kind: gotcha
description: ParseAnswer uses Go's case folding and space set, so a naive JavaScript port would accept or reject different inputs.
anchors:
  - path: source/toolkit/internal/reviewpost/answer.go
    blob: 17ad4f37fa68
confidence: verified
---

`ParseAnswer` (`source/toolkit/internal/reviewpost/answer.go:21-29`) uses `strings.TrimSpace`,
`strings.EqualFold` and `strings.ToLower`. Results reported from running a copy in Go:

- `agtk: d\u0130rect x` reads as `direct`: Go lowers U+0130 to `i`, JavaScript's `toLowerCase` gives
  `i` plus U+0307.
- `agt\u212A: stop` is accepted: `EqualFold` folds the Kelvin sign to `k`.
- A leading U+0085 is trimmed (JavaScript `trim` keeps it), and a leading U+FEFF is not (`trim` removes
  it).
