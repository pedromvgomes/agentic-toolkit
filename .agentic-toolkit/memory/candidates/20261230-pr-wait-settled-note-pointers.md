---
about: "the pr wait settled rule holds; an open question is gated by the same rule, and pointers moved"
saw:
  - source/toolkit/internal/prwait/prwait.go
targets: pr-wait-judges-a-failure-only-when-settled
verdict: still-true
---

`settled()` is at `prwait.go:619`, used at `:431` (action needed) and `:436` (question open, which
also needs a head with checks or two empty polls). `capLydite` is declared `:381`, set `:417-419`,
written to the result `:449`. `TestAClosedPullRequest...` not re-run.
