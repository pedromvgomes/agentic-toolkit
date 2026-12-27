---
about: "agtk monitor init: why it detects no metrics exporter, when it refuses over beta tracing, and what was tried"
saw:
  - source/toolkit/internal/monitor/telemetry.go
  - source/toolkit/internal/monitor/telemetry_test.go
---

`InitTelemetry` (source/toolkit/internal/monitor/telemetry.go) refuses over the three OTEL logs
variables, over `OTEL_EXPORTER_OTLP_HEADERS` or `OTEL_EXPORTER_OTLP_LOGS_HEADERS` set non-empty,
and over an `OTEL_LOG_TOOL_DETAILS` that is set and not on. When neither the file nor the
environment sets `OTEL_LOG_TOOL_DETAILS`, it refuses over an `OTEL_TRACES_EXPORTER` that is set and
not `none`, since turning tool details on adds command text to the person's own trace spans. Claude Code 2.1.358's logs exporter sends
the generic `OTEL_EXPORTER_OTLP_HEADERS` to the logs endpoint too, and setting
`OTEL_EXPORTER_OTLP_LOGS_HEADERS` does not remove it.

Under the same no-opt-in condition it refuses when `ENABLE_BETA_TRACING_DETAILED` is on and
`BETA_TRACING_ENDPOINT` is non-empty, even with `OTEL_TRACES_EXPORTER=none`: measured on Claude Code
2.1.358, command text reaches that endpoint only once `OTEL_LOG_TOOL_DETAILS=1`.

It also refuses over a non-empty `otelHeadersHelper` setting, read from the user settings file only:
Claude Code 2.1.358 sends the headers that script prints to the logs endpoint.

It does not read `OTEL_METRICS_EXPORTER`; its
one output line states, on every run, the conditions under which data goes elsewhere.

Tried and replaced: a warning or refusal per variable set. Each version was wrong for some
setup. Tool inputs reach logs and trace spans but never metrics, and `BETA_TRACING_ENDPOINT` diverts
logs only while `ENABLE_BETA_TRACING_DETAILED` is on, so refusing on the endpoint alone breaks
`agtk sync && agtk monitor init` for nothing. What a session exports also depends on Claude Code's
version, managed settings and the account, which init cannot see.
`TestTelemetrySaysTheSameWhateverElseIsConfigured` in telemetry_test.go pins the constant line.
