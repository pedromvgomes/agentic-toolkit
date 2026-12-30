---
name: verify-hash-path-orders-checks-differently
kind: gotcha
description: The two backlog verify paths order the hash and permission checks differently, so one input gets different refusal reasons; a port or shared case table must carry both.
anchors:
  - path: source/toolkit/internal/backlog/verify.go
    blob: 810a75f23c6c
confidence: verified
---

The full path checks the records, then permissions, then `handOver` hashes `trust.Body`
(`source/toolkit/internal/backlog/verify.go:184-228`). The GraphQL-blocked path checks the label events
and deleted author, then `handOver` on the REST `issue.Body`, then permissions (`:239-259`). An item with
a wrong hash and an author without write access is `author-lacks-write` on the first and
`body-hash-mismatch` on the second. The hash path also has no `IsZero` check on the queued event's time,
and never reads editors.
