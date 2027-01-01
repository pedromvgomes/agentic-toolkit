---
about: "agtk:queued is one constant: github.LabelQueued in the library, which backlog.LabelQueued names"
saw:
  - source/agentic-toolkit/github/labels.go
  - source/agentic-toolkit/backlog/labels.go
targets: queued-label-name-is-duplicated-in-githubapp
verdict: now-false
---

`github/labels.go:80` declares `LabelQueued`, which `LabelClient.AddLabelToIssue` refuses, and
`backlog/labels.go:27` defines its own `LabelQueued` from it. Neither string is duplicated.
