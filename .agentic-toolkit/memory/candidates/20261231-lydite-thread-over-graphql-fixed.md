---
about: "lydite's thread exclusion matches the bare bot login GraphQL gives"
saw:
  - source/agentic-toolkit/prwait/lydite.go
targets: pr-wait-lydite-thread-exclusion-may-not-match-over-graphql
verdict: now-false
---

`lyditeThread` (`prwait/lydite.go:86`) accepts `<app>[bot]`, or the bare `<app>` when the author is
typed a bot.
