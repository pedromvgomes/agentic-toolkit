---
name: a-429-can-cost-rows-at-outbox-bound-zero
kind: gotcha
description: An Outbox backlog drains one batch per export with no batch merging, and at bound 0 a failed send, a 429 included, loses rows; this matters when setting ingest's rate limit.
anchors:
  - path: source/toolkit/internal/usagestate/store.go
    blob: 72ccba3ba681
  - path: source/toolkit/internal/usageingest/send.go
    blob: 6c66661a5395
  - path: source/toolkit/internal/collector/flush.go
    blob: a9200c78e152
  - path: source/toolkit/internal/collector/forward.go
    blob: a3df9c671b67
confidence: verified
---

- Each `Stage` call writes its own batch and batches are not merged
  (`source/toolkit/internal/usagestate/store.go:128`, `:250`), so a drain after an outage is many
  requests of a few rows each (`Sender.Flush`, `source/toolkit/internal/usageingest/send.go:359`).
- With a bound, a failed send loses nothing: the batch stays, and after `DefaultAttempts` (4,
  `send.go:30`) the flush loop waits for the 30 s tick
  (`source/toolkit/internal/collector/flush.go:12`, `:39-44`).
- At bound 0, `forward` puts `usage.request_timeout` over the whole `Send`, retries included; a failure
  answers 503 and counts the unanswered rows lost
  (`source/toolkit/internal/collector/forward.go:45-61`). The exporter does not retry (ADR 0058).

See [[collector-sends-before-replying-at-bound-zero]].
