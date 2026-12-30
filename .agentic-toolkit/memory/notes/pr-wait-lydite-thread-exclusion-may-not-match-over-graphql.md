---
name: pr-wait-lydite-thread-exclusion-may-not-match-over-graphql
kind: gotcha
description: pr wait matches thread authors as <app>[bot], a suffix GraphQL does not send, so lydite's mutant threads are probably excluded only on the REST substitute route.
anchors:
  - path: source/toolkit/internal/prwait/lydite.go
    blob: 3d7a1a3efed7
  - path: source/toolkit/internal/githubapp/threads.go
    blob: 84a1dfe7b6b4
confidence: suspect
---

`lyditeThread` and `byLydite` require `<app>[bot]` (`source/toolkit/internal/prwait/lydite.go:74-85`).
The GraphQL thread query reads `author{login}` (`source/toolkit/internal/githubapp/threads.go:76`), and
`githubapp/thread_comments.go:58` states GraphQL names a bot without the suffix. The tests feed
`lydite[bot]` into the fake. Inferred from the code, not observed against GitHub. See
[[bot-login-suffix-differs-by-api]].
