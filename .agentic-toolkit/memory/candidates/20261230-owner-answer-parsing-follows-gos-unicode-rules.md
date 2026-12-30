---
about: "ParseAnswer accepts inputs a naive JavaScript port rejects or the reverse, because of Go's case folding and space set"
saw:
  - source/toolkit/internal/reviewpost/answer.go
---

Run with go on 2026-12-30 against a copy of `ParseAnswer`: `agtk: d\u0130rect x` reads as
`direct` (`strings.ToLower` maps U+0130 to `i`; JS `toLowerCase` gives `i` + U+0307),
`agt\u212A: stop` is accepted (`EqualFold` folds the Kelvin sign to `k`), a leading U+0085 is
trimmed (JS `trim` keeps it) and a leading U+FEFF is not (JS `trim` removes it).
