---
about: "githubapp.LabelClient refuses agtk:queued through its own queuedLabel constant, not backlog.LabelQueued"
saw:
  - source/toolkit/internal/githubapp/labels.go
  - source/toolkit/internal/backlog/full.go
---

`internal/githubapp/labels.go` declares an unexported `queuedLabel = "agtk:queued"` that
`LabelClient.AddLabelToIssue` compares against (case-insensitively, trimmed) before any request.
`backlog.LabelQueued` names the same label, but `githubapp` cannot import `backlog` (`backlog`
imports `githubapp`), so the two strings are independent and no test compares them. Renaming the
label in `internal/backlog/labels.go` leaves the refusal guarding the old name.

`backlog.Retire`/`Plan` (`internal/backlog/full.go`, `checkRetired`) refuse a retired list that
retires a canonical label or names `agtk:queued` as a replacement, so the client-side refusal is
the second of two guards on ADR 0028's rule that no code path of agtk applies the queuing label.
