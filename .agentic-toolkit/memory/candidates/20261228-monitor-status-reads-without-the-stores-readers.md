---
about: "agtk monitor status reads the usage state through ReadReport because every Store reader locks, creates or quarantines"
saw:
  - source/toolkit/internal/usagestate/report.go
  - source/toolkit/internal/usagestate/outbox.go
  - source/toolkit/internal/cli/monitor.go
  - source/toolkit/internal/monitor/status.go
---

- `Store.Stats` and `GetSession` take `usage.lock` and move a corrupt file aside; `monitorSettings`
  (`cli/monitor.go`) creates the state directory. A diagnosis built on any of them changes what it
  reports on. `ReadReport` (`usagestate/report.go`) takes no lock and names corrupt files instead.
- `PendingByDestination` counts rows per batch without deduplicating, so it can exceed `PendingRows`
  while a displaced batch and its replacement both exist.
- Rows bound to another token's destination are never sent by the running Collector, so `judgeHeld`
  (`monitor/status.go`) warns of them; the flush stamps say nothing about them.
