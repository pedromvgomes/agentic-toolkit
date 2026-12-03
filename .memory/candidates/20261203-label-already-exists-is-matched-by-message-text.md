---
about: "backlog label sync retries a create as an update only because the cli adapter matches the substring already_exists in githubapp.Error.Message"
saw:
  - source/toolkit/internal/cli/backlog.go
---

The retry in `backlog.Sync` (`source/toolkit/internal/backlog/sync.go`, `createLabel`) runs only
when the store returns `backlog.ErrLabelExists`. `githubapp.LabelClient.CreateLabel` returns a
plain 422 `*githubapp.Error`; the adapter `labelStore.CreateLabel` in
`source/toolkit/internal/cli/backlog.go` wraps it as `ErrLabelExists` when the message contains
`already_exists`. The message comes from `apiMessage`, which builds
`Validation Failed; Label name already_exists` from GitHub's `errors[]` item.
`TestACreateOfALabelThatExistsIsAnAlreadyExistsError` in
`source/toolkit/internal/githubapp/tests/labels_test.go` pins that string, so a change to
`apiMessage` fails there rather than silently disabling the retry.
