---
about: "Outbox Stage treats a given row as already pending only while a surviving batch holds its id; an id can sit in two batches after a crash"
saw:
  - source/toolkit/internal/usagestate/store.go
  - source/toolkit/internal/usagestate/outbox.go
  - source/toolkit/internal/usagestate/tests/recovery_test.go
---

`outbox.pending` in `source/toolkit/internal/usagestate/outbox.go` counts the batches holding each request id. `Stage` in `store.go` re-admits a given row whose only pending copy sits in a batch it displaces, so a row offered again to a full Outbox is never lost with the old batch. The new batch is written before the displaced ones are removed, so a crash between the two leaves an id in two batches; the count keeps `Stats.PendingRows` and `Dropped` from counting it twice (`tests/recovery_test.go`). Ingest's upsert on `request_id` absorbs the resend.
