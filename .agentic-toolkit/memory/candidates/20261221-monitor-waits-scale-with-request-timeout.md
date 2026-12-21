---
about: "monitor's shutdown bound, stop wait and lock bound all scale from usage.request_timeout, and a replacing start also compares the daemon's token key id and destination"
saw:
  - source/toolkit/internal/monitor/run.go
  - source/toolkit/internal/monitor/stop.go
  - source/toolkit/internal/monitor/start.go
  - source/toolkit/internal/collector/server.go
---

`usage.request_timeout` has no upper bound and the collector uses it twice per request (reading the body, then the synchronous ingest send), so `ShutdownTimeoutFor` in `source/toolkit/internal/monitor/run.go` is `max(20s, 2*rt+5s)`, `StopWaitFor` in `source/toolkit/internal/monitor/stop.go` adds 10s to it and `LockBoundFor` in the same file adds the 10s start wait on top: a fixed 20s/30s/60s lets a send in flight be cut off, or a concurrent `agtk monitor start` fail with `ErrBusy`, once the timeout exceeds about 10s. The CLI wires all three from the config.

`Start` in `source/toolkit/internal/monitor/start.go` treats a daemon of this version as current only when the identity answer's `key_id` and `destination` (served by `handleIdentity` in `source/toolkit/internal/collector/server.go`) match the token `usagetoken.Resolve` returns now. The daemon resolves its token once at startup, so without the comparison a rotated token leaves it sending with the old one. A daemon that reports neither field is replaced.
