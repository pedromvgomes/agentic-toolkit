---
about: "GitHub still holds a commit a force push removed, so githubhistory decides by comparing with the branch head, never by whether GitHub holds it"
saw:
  - source/agentic-toolkit/githubhistory/githubhistory.go
  - source/toolkit/internal/reviewloop/history_sources_test.go
---

`githubhistory.History.IsAncestor` compares the two commits; `ResolveCommit` alone says GitHub holds
one, which it does for an orphaned commit. A 404 counts as "no such commit" only when the branch head
is still readable (`missing`). `history_sources_test.go` runs one table against a clone and a fake
GitHub.
