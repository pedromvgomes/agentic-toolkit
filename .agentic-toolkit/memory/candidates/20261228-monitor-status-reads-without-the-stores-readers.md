---
about: "agtk monitor status reads the usage state through ReadReport because every Store reader locks, creates or quarantines"
saw:
  - source/toolkit/internal/usagestate/report.go
  - source/toolkit/internal/usagestate/outbox.go
  - source/toolkit/internal/cli/monitor.go
  - source/toolkit/internal/monitor/status.go
  - source/toolkit/internal/sessionreg/probe.go
---

- `Store.Stats` and `GetSession` take `usage.lock` and move a corrupt file aside; `monitorSettings`
  (`cli/monitor.go`) creates the state directory. A diagnosis built on any of them changes what it
  reports on. `ReadReport` (`usagestate/report.go`) takes no lock and names corrupt files instead.
- `PendingByDestination` counts rows per batch without deduplicating, so it can exceed `PendingRows`
  while a displaced batch and its replacement both exist.
- Rows bound to another token's destination are never sent by the running Collector, so `judgeHeld`
  (`monitor/status.go`) warns of them; the flush stamps say nothing about them.
- A free port and a held one are told apart by whether the dial fails (`sessionreg/probe.go`). An error
  after connecting is retried once, since a stopping Collector resets the connections still queued and
  `Stop` waits for it only when the port reads as free.
- The status process's own probe of Ingest does not show that the Collector can deliver: the Collector
  keeps the proxy and CA variables of the shell that started it.
