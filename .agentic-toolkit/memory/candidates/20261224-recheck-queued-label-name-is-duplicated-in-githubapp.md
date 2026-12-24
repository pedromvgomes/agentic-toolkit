---
about: "agtk:queued is still spelled independently in githubapp and backlog"
saw:
  - source/toolkit/internal/githubapp/labels.go
targets: queued-label-name-is-duplicated-in-githubapp
verdict: still-true
---

githubapp/labels.go:86 queuedLabel; backlog/labels.go:23 LabelQueued.
