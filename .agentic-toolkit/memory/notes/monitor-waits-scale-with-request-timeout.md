---
name: monitor-waits-scale-with-request-timeout
kind: invariant
description: The monitor's shutdown, stop and lock waits must all derive from usage.request_timeout, and start must compare the daemon's token key id and destination, or sends are cut off and a rotated token goes unused.
anchors:
  - path: source/toolkit/internal/monitor/run.go
    blob: 4659070ea677
  - path: source/toolkit/internal/monitor/stop.go
    blob: 6d8277d3a266
  - path: source/toolkit/internal/monitor/start.go
    blob: e90edad30a26
  - path: source/toolkit/internal/collector/server.go
    blob: e80a625cf2de
  - path: source/toolkit/internal/cli/monitor.go
    blob: 254167038dc8
confidence: verified
---

One collector request can spend `usage.request_timeout` twice, reading the body and then sending to
ingest, so each wait is built on the one below it:

- `ShutdownTimeoutFor`: `max(20s, 2*rt + 5s)` (`source/toolkit/internal/monitor/run.go:28`)
- `StopWaitFor`: that plus 10s (`source/toolkit/internal/monitor/stop.go:290`)
- `LockBoundFor`: `max(60s, StopWaitFor + 10s start wait + 10s)` (`stop.go:301`)

A fixed value at any level abandons a send in flight, or makes a concurrent command fail with
`ErrBusy` while the holder is still working. The CLI wires the last two from the config
(`source/toolkit/internal/cli/monitor.go:106-107`, `:129`).

`Start` treats a running daemon as current only when its version, `KeyID` and `Destination` all match
(`source/toolkit/internal/monitor/start.go:175`), against the token `usagetoken.Resolve` returns now
(`:117-118`) and what `handleIdentity` serves (`source/toolkit/internal/collector/server.go:190-198`).
Comparing the version alone would leave a daemon sending with a token since rotated. A daemon that
reports neither field differs from every token and is replaced (`probe.go:36-39`).
