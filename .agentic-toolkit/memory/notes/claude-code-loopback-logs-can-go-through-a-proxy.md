---
name: claude-code-loopback-logs-can-go-through-a-proxy
kind: rationale
description: MinClaudeVersion is 2.1.217 because older Claude Code versions can send loopback logs through a proxy, or managed OTLP headers to the loopback endpoint.
anchors:
  - path: source/toolkit/internal/provider/monitor.go
    blob: 0ede10929fa0
  - path: source/toolkit/internal/monitor/telemetry.go
    blob: 325c500658f2
confidence: suspect
---

`MinClaudeVersion` is `2.1.217` (`source/toolkit/internal/provider/monitor.go:31`), and `monitor init`
refuses an older `claude` (`source/toolkit/internal/monitor/telemetry.go:268-279`; an unreadable version
is not refused).

The measurements behind it were reported from `claude -p` runs against a recording listener and proxy,
with only `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` set to loopback and `HTTP_PROXY`/`HTTPS_PROXY` set. The
curator did not re-run them:

- `NO_PROXY=127.0.0.1`: 2.1.42, 2.1.100 and 2.1.109 to 2.1.112 were proxied; versions tried from 2.1.113
  to 2.1.358 went direct.
- `NO_PROXY` unset: 2.1.190 was proxied; 2.1.191, 2.1.217 and 2.1.358 went direct.
- Up to 2.1.216, OTLP headers in managed settings go to the loopback endpoint with the logs
  (docs/adr/0058).

To repeat a sweep, run without `NO_PROXY` (cloud shells set it, which makes 2.1.113 to 2.1.190 look
direct), and also run without a proxy, because a session that ends at once exports nothing.
