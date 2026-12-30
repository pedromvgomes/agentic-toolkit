---
about: "pr wait compares GraphQL thread authors with <app>[bot], which GraphQL does not spell, so lydite's mutant threads are probably only left out on the REST substitute route"
saw:
  - source/toolkit/internal/prwait/lydite.go
  - source/toolkit/internal/githubapp/threads.go
---

`lyditeThread`/`byLydite` (`prwait/lydite.go`) require `<app>[bot]`. `readReviewThreadsGraphQL`
(`githubapp/threads.go`) returns `author{login}` unchanged, and `replies.go` and
`thread_comments.go` state GraphQL names a bot without the suffix. The tests feed `lydite[bot]`
into the fake. Inferred from the code on 2026-12-30, not observed against GitHub.
