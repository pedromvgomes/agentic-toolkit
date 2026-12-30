---
name: label-already-exists-is-matched-by-message-text
kind: gotcha
description: Backlog label sync retries a create as an update only because the cli adapter matches the substring already_exists in a 422's message.
anchors:
  - path: source/toolkit/internal/cli/backlog.go
    blob: dd1ad591bb7b
  - path: source/toolkit/internal/backlog/sync.go
    blob: 4821a7f473a7
confidence: verified
---

The retry in `backlog.Sync` (`source/toolkit/internal/backlog/sync.go:128`,
`errors.Is(createErr, ErrLabelExists)`) runs only when the store returns `backlog.ErrLabelExists`.
`githubapp.LabelClient.CreateLabel` returns a plain 422 `*githubapp.Error`; the adapter `CreateLabel`
(`source/toolkit/internal/cli/backlog.go:721-722`) wraps it as `ErrLabelExists` when the message
contains `already_exists`. The message is `Validation Failed; Label name already_exists`, built from
GitHub's `errors[]` item, and `source/toolkit/internal/githubapp/tests/labels_test.go:268` pins that
string, so a change to how it is built fails there rather than silently disabling the retry.
