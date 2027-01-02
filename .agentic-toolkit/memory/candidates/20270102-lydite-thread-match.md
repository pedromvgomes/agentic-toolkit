---
about: "the lydite thread exclusion accepts a bare <app> login on an account typed a bot, so it matches over GraphQL"
saw:
  - source/agentic-toolkit/prwait/lydite.go
  - source/agentic-toolkit/github/threads.go
targets: pr-wait-lydite-thread-exclusion-may-not-match-over-graphql
verdict: now-false
---

`lyditeThread` (`prwait/lydite.go:86-90`) matches `<app>[bot]`, or `<app>` when `RootBot`/`LastBot`.
`ReviewThreadsAsViewer` reads `author{login __typename}` and sets both flags (`github/threads.go`,
`reviewThreadsQuery` and `readReviewThreadsGraphQL`). Not observed against GitHub.
