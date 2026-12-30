---
name: collector-sends-before-replying-at-bound-zero
kind: invariant
description: With an Outbox bound of 0 the Collector sends to ingest before answering, because the exporter does not retry, and stamps the flush state as a flush does.
anchors:
  - path: source/toolkit/internal/collector/forward.go
    blob: a3df9c671b67
  - path: source/toolkit/internal/collector/flush.go
    blob: a9200c78e152
  - path: source/toolkit/internal/collector/server.go
    blob: d51999db6b85
  - path: source/toolkit/internal/usagestate/store.go
    blob: 72ccba3ba681
  - path: source/toolkit/internal/usagestate/flushstate.go
    blob: 91ed4c4c771b
  - path: source/toolkit/internal/monitor/status.go
    blob: 9e27463d07f9
confidence: verified
---

`forward` (`source/toolkit/internal/collector/forward.go:27`) takes the send-now path when `Stage`
reports `NotHeld > 0` (`:41`), which happens only at bound 0
(`source/toolkit/internal/usagestate/store.go:129-131`).

- The send runs under the context `forward` is given plus the request timeout (`forward.go:45-50`).
  `handleLogs` passes `context.WithoutCancel` (`collector/server.go:307`): ingest may store rows whose
  request the exporter abandoned.
- A failed send answers 503 and counts as lost only the rows ingest never answered (`forward.go:57-61`).
  `failed` gets the outer context, so a request timeout is stamped and a shutdown cut-off is not
  (`:59-60`, `flush.go:103-106`).
- Rows ingest refused are logged through `LogRejected`, under no batch (`forward.go:56`).
- `Stage` returns before its dedupe at bound 0, so `firstOfEachID` (`forward.go:44`, `:71`) drops
  repeated ids.

Both paths stamp success with `RecordFlushIfDrained` (`forward.go:65`, `flush.go:70`). It declines only
while a batch bound to the Store's **own** destination is pending, which can be staged during the send;
a batch held for another token's destination does not hold the stamp back
(`source/toolkit/internal/usagestate/flushstate.go:112-134`). `flush.json` names the destination of its
stamps, and a Store bound to another starts them from zero (`flushstate.go:186-188`).
`monitor status` hides stamps naming another destination than the running Collector's, and shows ones
that name none (`source/toolkit/internal/monitor/status.go:181`), so a replaced token's failure does
not read as the new token's.

After a failed flush the loop ignores triggers until the next tick (`flush.go:39-44`), so a new export
does not retry at once.
