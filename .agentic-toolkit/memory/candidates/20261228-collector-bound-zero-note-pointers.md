---
about: "bound-0 send note holds; context.WithoutCancel is applied in handleLogs, not in forward"
saw:
  - source/toolkit/internal/collector/server.go
  - source/toolkit/internal/collector/forward.go
  - source/toolkit/internal/collector/flush.go
targets: collector-sends-before-replying-at-bound-zero
verdict: still-true
---

Read all three files. `context.WithoutCancel` is in `handleLogs` (`collector/server.go:306`); the
request timeout is added in `forward` (`collector/forward.go:42-46`). `forward` starts at
`forward.go:24`; `RecordFlushIfDrained` is at `flush.go:70`; the loop's skip of triggers after a
failure is at `flush.go:39-42`.
