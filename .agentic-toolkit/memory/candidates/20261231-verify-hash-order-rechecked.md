---
about: "the two verify paths still order the hash and permission checks differently"
saw:
  - source/toolkit/internal/backlog/verify.go
targets: verify-hash-path-orders-checks-differently
verdict: still-true
---

Read `backlog/verify.go`: `Verify` ends with `queuerAndAuthor`, the editor permission loop, then
`handOver`; `verifyByHash` calls `handOver` before `queuerAndAuthor`. Line numbers in the note were
not compared one by one.
