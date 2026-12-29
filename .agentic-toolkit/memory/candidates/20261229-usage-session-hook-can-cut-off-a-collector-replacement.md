---
about: "The usage session-start hook's 30s timeout is shorter than a Collector replacement can take"
saw:
  - "implementing backlog item #150"
---

The hook runs `agtk monitor start` before `agtk session init` under `timeout: 30`
(`.agentic-toolkit/catalog/hooks/usage-claude-session-start.yaml`). `monitor start` stops a running
Collector of another version, key or destination and spawns the new one only after it exits
(`source/toolkit/internal/monitor/start.go`). The stop can outlast 30s when the old one drains
against an ingest that does not answer (`source/toolkit/internal/monitor/run.go`), chiefly at
`usage.outbox_max_bytes: 0`. A hook killed there leaves no Collector until a later session start.
