---
name: queued-label-name-is-duplicated-in-githubapp
kind: gotcha
description: githubapp.LabelClient refuses agtk:queued through its own queuedLabel constant, not backlog.LabelQueued, and no test compares the two.
anchors:
  - path: source/toolkit/internal/githubapp/labels.go
    blob: 10e2be14f438
  - path: source/toolkit/internal/backlog/labels.go
    blob: f20e37f1a9ed
  - path: source/toolkit/internal/backlog/full.go
    blob: 77cb1bc7576f
confidence: verified
---

`githubapp/labels.go:86` declares an unexported `queuedLabel = "agtk:queued"` that `LabelClient.AddLabelToIssue`
compares against (case-insensitively, trimmed) before any request. `backlog.LabelQueued` (`backlog/labels.go:21`) names
the same label, but `githubapp` cannot import `backlog` (`backlog` imports `githubapp`), so the two strings are
independent. Renaming the label in `backlog/labels.go` leaves the refusal guarding the old name.

`backlog.Retire`/`Plan` (`backlog/full.go`, `checkRetired`) refuse a retired list that retires a canonical label or
names `agtk:queued` as a replacement, so the client-side refusal is the second of two guards on ADR 0028's rule that no
code path of agtk applies the queuing label. See [[state-change-never-applies-queued]].
