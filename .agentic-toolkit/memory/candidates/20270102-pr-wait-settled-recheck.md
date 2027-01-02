---
about: "pr wait still judges a failure only once settled; the code lives in the library's prwait"
saw:
  - source/agentic-toolkit/prwait/prwait.go
targets: pr-wait-judges-a-failure-only-when-settled
verdict: still-true
---

`judgement.settled` is true for an empty head or when every pending item is `lydite/referral`;
`State.take` returns action-needed only when `FailFast` or `settled()` (`prwait/prwait.go`).
