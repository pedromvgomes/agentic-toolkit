---
about: "monitor wait-scaling note was opened but not re-checked"
saw:
  - source/toolkit/internal/monitor/run.go
targets: monitor-waits-scale-with-request-timeout
verdict: unchecked
---

The task was the ingest wire contract; `stop.go` and `start.go` were not read.
