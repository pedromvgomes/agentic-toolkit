---
name: a-lost-pr-ledger-forgets-its-entries
kind: gotcha
description: A pr-phase review ledger lost to a branch rewrite restarts with no entries and no answers, so it cannot be read as the standing findings of a pull request.
anchors:
  - path: source/toolkit/internal/reviewloop/reviewloop.go
    blob: 2e784661a7cb
  - path: source/toolkit/internal/reviewloop/ledger.go
    blob: 4b8e80e55908
confidence: verified
---

When the recorded history is gone, `readForBegin`
(`source/toolkit/internal/reviewloop/reviewloop.go:241`) writes a new ledger with empty `entries`
(`:272-273`). It carries over `carried_in` and asked questions (`:274-286`), not `answers`. A finding
whose report was rejected sits only under `open` (`RejectReport`,
`source/toolkit/internal/reviewloop/ledger.go:423`). So neither an absent finding nor an absent
clearance in the pr ledger says anything about the pull request itself, and a command other than the
loop that decides on this file inherits each of those gaps.
