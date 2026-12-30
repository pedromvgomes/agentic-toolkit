---
name: claude-code-merges-otlp-headers-differently-per-protocol
kind: gotcha
description: Claude Code treats the generic and per-signal OTLP header variables differently, so header text cannot be moved from one to the other unchanged.
anchors:
  - path: source/toolkit/internal/provider/provider.go
    blob: 52ff958c8712
confidence: suspect
---

A run's telemetry variables are set in `source/toolkit/internal/provider/provider.go:138-147`, which
blanks both header variables. The behaviour below was reported from measurements with Claude Code
2.1.358 against local HTTP and gRPC listeners, and the curator did not re-run them:

- `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` and `_LOGS_PROTOCOL` win over the generic ones.
- `OTEL_EXPORTER_OTLP_HEADERS` is merged into the logs request even when
  `OTEL_EXPORTER_OTLP_LOGS_HEADERS` is empty.
- On a key both lists hold, the generic value wins over HTTP and the traces value wins over gRPC.
- Over HTTP the generic value is sent as written. The per-signal one is cut at the first `;` and
  percent-decoded, and a value that does not decode (`100%`) is dropped.
- A traces exporter with no protocol exports protobuf. The source of 2.1.42 throws there instead.
- Traces are exported only with `CLAUDE_CODE_ENHANCED_TELEMETRY_BETA=1` and `OTEL_TRACES_EXPORTER=otlp`.
