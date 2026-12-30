---
about: "the two verify paths order the hash and permission checks differently, so one input gets different reasons"
saw:
  - source/toolkit/internal/backlog/verify.go
---

Full path: record checks, then permissions, then handOver hashes `trust.Body` (`verify.go:184-228`).
GraphQL-blocked path: events, deleted author, handOver on the REST `issue.Body`, then permissions
(`verify.go:239-259`). An item with a wrong hash and an author without write access is
author-lacks-write on the first and body-hash-mismatch on the second. The hash path also has no
IsZero check on the queued event's time and never reads editors. A port or a shared case table
must carry both orders.
