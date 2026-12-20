---
about: "The Collector learns whether the Outbox bound is 0 from Stage's NotHeld count, not from a getter, and at bound 0 it sends before replying because the exporter does not retry"
saw:
  - source/toolkit/internal/collector/forward.go
  - source/toolkit/internal/usagestate/store.go
  - source/toolkit/internal/collector/flush.go
---

`forward` in `source/toolkit/internal/collector/forward.go` takes the bound-0 path when `Stage` reports `NotHeld > 0`; `usagestate.Store` in `source/toolkit/internal/usagestate/store.go` has no accessor for its bound. At bound 0 the send happens before the HTTP reply, under `context.WithoutCancel` plus the request timeout, and any send error answers 503 and counts as lost each row of the request ingest never answered (the parts `Sender.Send` returns counts for), since the exporter does not retry and a 200 would acknowledge a row ingest never saw. Stage does not dedupe at bound 0, so `firstOfEachID` drops repeated request ids within one request itself.

`flush` in `source/toolkit/internal/collector/flush.go` stamps `RecordFlushIfDrained` and never plain `RecordFlush`, because a plain stamp would claim the Outbox drained over a batch staged during the send or held for another destination. After a failed flush the loop ignores triggers until the next tick.
