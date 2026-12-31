---
about: "ParseAnswer still uses TrimSpace, EqualFold and ToLower"
saw:
  - source/toolkit/internal/reviewpost/answer.go
targets: owner-answer-parsing-follows-gos-unicode-rules
verdict: still-true
---

`ParseAnswer` is `reviewpost/answer.go:22-30`. The reported runtime results were not re-run.
