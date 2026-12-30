---
name: monitor-status-reads-without-the-stores-readers
kind: rationale
description: agtk monitor status reads usage state through ReadReport because the Store's own readers lock, create or quarantine, which would change what is being diagnosed.
anchors:
  - path: source/toolkit/internal/usagestate/report.go
    blob: 1fe3df2779cb
  - path: source/toolkit/internal/monitor/status.go
    blob: 9e27463d07f9
confidence: verified
---

`ReadReport` (`source/toolkit/internal/usagestate/report.go:41-50`) takes no lock, creates nothing and
moves nothing aside, so it never waits for the Collector and names corrupt files instead. The Store's
own readers, such as `Stats` (`usagestate/store.go:454`), do those things.

`PendingByDestination` sums rows per batch without deduplicating (`report.go:96-99`), so it can exceed
the pending row count while a displaced batch and its replacement both exist.

Rows bound to another token's destination are never sent by the running Collector, so `judgeHeld`
(`source/toolkit/internal/monitor/status.go:205-207`) warns of them; the flush stamps say nothing about
them.
