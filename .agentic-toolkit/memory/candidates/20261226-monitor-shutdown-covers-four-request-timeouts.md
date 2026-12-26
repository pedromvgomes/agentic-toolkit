---
about: "the monitor's shutdown bound is four request timeouts plus 5s and at least 30s, because the collector also sends the rows it holds for child sessions when it stops"
targets: monitor-waits-scale-with-request-timeout
verdict: now-false
saw:
  - source/toolkit/internal/monitor/run.go
  - source/toolkit/internal/monitor/stop.go
  - source/toolkit/internal/collector/children.go
---

`ShutdownTimeoutFor` (`monitor/run.go`) is `max(30s, 4*rt + 5s)`, not `max(20s, 2*rt + 5s)`. Four sends or
reads can follow each other at shutdown: a handler reading its body, that handler's send, a child's settlement
already under way, and the last send of the rows still held (`settleAll` in `collector/children.go` waits for
the settlements before it sends). A shorter bound counts rows as lost whose exporter was already answered 200.
`StopWaitFor` and `LockBoundFor` (`monitor/stop.go`) still derive from it, so the rest of the note holds.
