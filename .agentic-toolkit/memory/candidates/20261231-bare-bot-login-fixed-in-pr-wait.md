---
about: "agtk pr wait matches a bot under `<slug>[bot]` or, when the account is typed a bot, the bare `<slug>`"
saw:
  - source/agentic-toolkit/prwait/lydite.go
  - source/agentic-toolkit/prwait/prwait.go
---

`lyditeThread` and `answeredBy` accept a bare login only with `ReviewThread.LastBot` or `RootBot`
set (`source/agentic-toolkit/prwait/lydite.go`, `source/agentic-toolkit/prwait/prwait.go`). The
note `pr-wait-lydite-thread-exclusion-may-not-match-over-graphql` describes a mismatch this code
does not have.
