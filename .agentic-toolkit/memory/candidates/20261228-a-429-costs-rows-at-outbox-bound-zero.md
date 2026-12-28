---
about: "the Collector drains an Outbox backlog unpaced, one request per export batch, and at bound 0 a 429 can lose rows"
saw:
  - source/toolkit/internal/collector/flush.go
  - source/toolkit/internal/collector/forward.go
  - source/toolkit/internal/usageingest/send.go
  - source/toolkit/internal/usagestate/store.go
---

Matters to whoever sets the ingest endpoint's rate limit.

- Each `Stage` call writes its own batch and batches are never merged (`usagestate/store.go` Stage,
  one `writeBatch`). `Sender.Flush` posts them one after another with no pause (`usageingest/send.go`
  Flush), so a drain after an outage runs at network speed, many requests of a few rows each.
- With a bound, a 429 loses nothing: the batch stays, and after `DefaultAttempts` (4) the flush loop
  waits for the 30 s tick (`collector/flush.go` flushLoop).
- At bound 0, `forward` (`collector/forward.go`) puts `usage.request_timeout` over the whole `Send`,
  retries included; a failure answers 503 and counts the rows lost, and the exporter does not retry
  (ADR 0058).
