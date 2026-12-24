---
name: collector-sends-before-replying-at-bound-zero
kind: invariant
description: With an Outbox bound of 0 the Collector sends to ingest before answering, because the exporter does not retry and a 200 would acknowledge rows nobody holds; it learns the bound from Stage's NotHeld.
anchors:
  - path: source/toolkit/internal/collector/forward.go
    blob: fbef21744676
  - path: source/toolkit/internal/collector/flush.go
    blob: 4fe4cc37cf18
  - path: source/toolkit/internal/usagestate/store.go
    blob: b022ab19033b
confidence: verified
---

`forward` (`source/toolkit/internal/collector/forward.go:23`) takes the send-now path when `Stage`
reports `NotHeld > 0` (`:37`), which happens only at bound 0
(`source/toolkit/internal/usagestate/store.go:124-127`).

- The send runs under `context.WithoutCancel` plus the request timeout (`forward.go:41-46`): ingest
  may store rows whose request the exporter abandoned.
- A failed send answers 503 and counts as lost only the rows ingest never answered (`:50-52`).
- `Stage` returns before its dedupe at bound 0, so `firstOfEachID` (`:59`) drops repeated ids.

On the held path, `flush` stamps success with `RecordFlushIfDrained`
(`source/toolkit/internal/collector/flush.go:68`), since rows can be staged during the send or be
held for another destination. After a failed flush the loop ignores triggers until the next tick
(`flush.go:37-40`), so a new export does not retry at once.
