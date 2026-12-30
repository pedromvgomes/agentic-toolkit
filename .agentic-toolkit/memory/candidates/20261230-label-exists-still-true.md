---
about: "the already_exists substring match still lives in the cli adapter"
saw:
  - source/toolkit/internal/cli/backlog.go
  - source/toolkit/internal/backlog/sync.go
targets: label-already-exists-is-matched-by-message-text
verdict: still-true
---

`cli/backlog.go:718-724` (labelStore.CreateLabel) wraps a 422 containing already_exists as ErrLabelExists;
`backlog/sync.go:128` tests it. The test named in the note was not re-checked.
