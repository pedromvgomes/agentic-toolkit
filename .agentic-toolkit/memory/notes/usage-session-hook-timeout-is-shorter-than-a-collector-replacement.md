---
name: usage-session-hook-timeout-is-shorter-than-a-collector-replacement
kind: gotcha
description: The usage session-start hook's 30s timeout is shorter than the wait for stopping an old Collector can be, so a killed hook can leave no Collector until a later session.
anchors:
  - path: .agentic-toolkit/catalog/hooks/usage-claude-session-start.yaml
    blob: e6a9abea4d3f
  - path: source/toolkit/internal/monitor/start.go
    blob: f4df5897cdf0
  - path: source/toolkit/internal/monitor/stop.go
    blob: 6d688b2e0d0b
  - path: source/toolkit/internal/monitor/run.go
    blob: bd911ede2968
confidence: verified
---

The hook runs `agtk monitor start` before `agtk session init` under `timeout: 30`
(`.agentic-toolkit/catalog/hooks/usage-claude-session-start.yaml:14-17`). `Start` replaces a Collector of
another version, key or destination (`source/toolkit/internal/monitor/start.go:176`), and the stop wait
is `ShutdownTimeoutFor` plus slack, where the former is at least 30s
(`monitor/stop.go:292-293`, `monitor/run.go:29-30`). A drain against an ingest that does not answer can
therefore outlast the hook, chiefly at `usage.outbox_max_bytes: 0`. That a killed hook leaves the new
Collector unspawned was inferred from the code, not observed. See
[[monitor-waits-scale-with-request-timeout]].
