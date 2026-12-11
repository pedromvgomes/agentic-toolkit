---
name: label-already-exists-is-matched-by-message-text
kind: gotcha
description: Backlog label sync retries a create as an update only because the cli adapter matches the substring already_exists in a 422's message.
anchors:
  - path: source/toolkit/internal/cli/backlog.go
    blob: 3f56a52256a8
  - path: source/toolkit/internal/backlog/sync.go
    blob: 4821a7f473a7
confidence: verified
---

The retry in `backlog.Sync` (`backlog/sync.go:128`, `errors.Is(createErr, ErrLabelExists)`) runs only when the store
returns `backlog.ErrLabelExists`. `githubapp.LabelClient.CreateLabel` returns a plain 422 `*githubapp.Error`; the
adapter `CreateLabel` in `cli/backlog.go:686` wraps it as `ErrLabelExists` when the message contains `already_exists`.
The message comes from `apiMessage`, which builds `Validation Failed; Label name already_exists` from GitHub's
`errors[]` item. `TestACreateOfALabelThatExistsIsAnAlreadyExistsError`
(`githubapp/tests/labels_test.go`) pins that string, so a change to `apiMessage` fails there rather than silently
disabling the retry.
