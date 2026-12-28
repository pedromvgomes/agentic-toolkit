---
about: "bound-0 send note: a batch held for another destination does not hold the flush stamp back, and a bound-0 forward stamps too"
saw:
  - source/toolkit/internal/collector/server.go
  - source/toolkit/internal/collector/forward.go
  - source/toolkit/internal/collector/flush.go
  - source/toolkit/internal/usagestate/flushstate.go
targets: collector-sends-before-replying-at-bound-zero
verdict: now-false
---

The send-before-reply part holds. The last paragraph does not:

- `RecordFlushIfDrained` (`usagestate/flushstate.go`) declines only while a batch bound to the Store's
  own destination is pending, which can be staged during the send. A batch held for another token's
  destination does not hold the stamp back. If it did, one batch of a replaced token would leave an old
  failure as the newest stamp for good, and `agtk monitor status` compares the two times.
- `forward` (`collector/forward.go`) stamps success and failure at bound 0 as `flush` does. It passes
  `failed` the context it was given and not the request-timeout one, so a timeout is recorded and a
  shutdown cut-off is not.
- `context.WithoutCancel` is in `handleLogs` (`collector/server.go`), not in `forward`.
