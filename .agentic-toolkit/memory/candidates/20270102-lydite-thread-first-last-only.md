---
about: "pr wait's lydite-only thread exclusion sees only a thread's first and last authors; ReadHead's sees every author"
saw:
  - source/agentic-toolkit/prwait/prwait.go
  - source/agentic-toolkit/prwait/head.go
  - source/agentic-toolkit/prwait/lydite.go
  - source/agentic-toolkit/github/threads.go
---

`Poll` (`source/agentic-toolkit/prwait/prwait.go`) leaves out a thread by `lyditeThread` alone, which
reads the root and latest authors, so a person's comment between two of lydite's does not make it wait.
`ReadHead` (`source/agentic-toolkit/prwait/head.go`) also requires `github.ReviewThread.SoleAuthor`,
which is false when an author is deleted or the thread has more comments than were read.
