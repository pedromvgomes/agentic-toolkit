---
about: "the lydite-only thread exclusion sees only a thread's first and last authors"
saw:
  - source/agentic-toolkit/prwait/prwait.go
  - source/agentic-toolkit/github/threads.go
---

`github.ReviewThread` (`source/agentic-toolkit/github/threads.go`) carries the root and latest authors
only. `judge` (`source/agentic-toolkit/prwait/prwait.go`) therefore cannot tell that somebody else wrote
in between; `ReadHead` (`source/agentic-toolkit/prwait/head.go`) shares it.
