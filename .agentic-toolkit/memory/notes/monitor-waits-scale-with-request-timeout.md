---
name: monitor-waits-scale-with-request-timeout
kind: invariant
description: The monitor's shutdown (four request timeouts plus margin), stop and lock waits all derive from usage.request_timeout, and start compares the daemon's version, token key id and destination.
anchors:
  - path: source/toolkit/internal/monitor/run.go
    blob: bd911ede2968
  - path: source/toolkit/internal/monitor/stop.go
    blob: 6d688b2e0d0b
  - path: source/toolkit/internal/monitor/start.go
    blob: f4df5897cdf0
  - path: source/toolkit/internal/collector/server.go
    blob: d51999db6b85
  - path: source/toolkit/internal/collector/children.go
    blob: ca340a4dd07c
  - path: source/toolkit/internal/cli/monitor.go
    blob: c901f12db865
confidence: verified
---

Each wait is built on the one below it:

- `ShutdownTimeoutFor`: `max(30s, 4*rt + 5s)` (`source/toolkit/internal/monitor/run.go:29-30`,
  `DefaultShutdownTimeout` at `:18`).
- `StopWaitFor`: that plus `unwindSlack` (`source/toolkit/internal/monitor/stop.go:292-293`).
- `LockBoundFor`: `max(DefaultLockBound, StopWaitFor + DefaultStartWait + 10s)` (`stop.go:303-304`).

It is four timeouts because four sends or reads can follow each other at shutdown: a handler reading
its body, that handler's send, a child's settlement already under way, and the last send of the rows
still held (`Shutdown`, `source/toolkit/internal/collector/server.go:194-197`; `settleAll`,
`collector/children.go:216`). A shorter bound counts rows as lost whose exporter was already answered
200. A fixed value at any level abandons a send in flight, or makes a concurrent command fail while
the holder is still working. The CLI wires the last two from the config
(`source/toolkit/internal/cli/monitor.go:198-199`, `:221`).

`Start` treats a running daemon as current only when its version, `KeyID` and `Destination` all match
(`source/toolkit/internal/monitor/start.go:176`), against the token `usagetoken.Resolve` returns now
(`:118`) and what `handleIdentity` serves (`collector/server.go:220-229`). Comparing the version alone
would leave a daemon sending with a token since rotated.
