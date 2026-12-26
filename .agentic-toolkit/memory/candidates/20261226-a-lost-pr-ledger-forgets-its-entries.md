---
about: "a pr-phase review ledger lost to a branch rewrite starts again with no entries and no answers, so it cannot be read as the standing findings of a pull request"
saw:
  - source/toolkit/internal/reviewloop/reviewloop.go
  - source/toolkit/internal/reviewloop/ledger.go
  - source/toolkit/internal/reviewloop/state.go
---

When the last recorded head has left the branch's history, `readForBegin` (`reviewloop.go`) writes a new ledger
with empty `entries`. It keeps `carried_in` and the closed `questions`, and drops `answers`. A finding whose
report was rejected sits only in `open.findings` (`RejectReport`, `ledger.go`). So neither an absent finding nor
an absent clearance in `loops/<branch>/pr.json` says anything about the pull request itself. A command other than
the loop that decides on this file inherits every one of those gaps.
