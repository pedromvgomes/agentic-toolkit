---
about: "review.MatchGlob has no malformed state and reads a partial ** as *"
saw:
  - source/toolkit/internal/review/glob.go
  - source/toolkit/internal/riskassess/riskassess.go
---

`MatchGlob` (`source/toolkit/internal/review/glob.go`) returns only a bool. `**` crosses segments only
as a whole segment; inside a longer one it acts as `*`. Brackets, braces, backslash and a leading `!`
are literal. A caller guarding something with a glob checks for these itself, as `malformed` in
`source/toolkit/internal/riskassess/riskassess.go` does.
