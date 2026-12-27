---
about: "agtk monitor init: why it reads no other telemetry variable, and what was tried"
saw:
  - source/toolkit/internal/monitor/telemetry.go
  - source/toolkit/internal/monitor/telemetry_test.go
---

`InitTelemetry` (source/toolkit/internal/monitor/telemetry.go) refuses over the three OTEL logs
variables and over an `OTEL_LOG_TOOL_DETAILS` that is set and not on. It does not read `OTEL_TRACES_EXPORTER`, `OTEL_METRICS_EXPORTER`, `BETA_TRACING_ENDPOINT`
or `ENABLE_BETA_TRACING_DETAILED`; its one output line states, on every run, the conditions under
which data goes elsewhere.

Tried and replaced: detecting those variables to warn or refuse. Each version was wrong for some
setup. Tool inputs reach logs and trace spans but never metrics, and `BETA_TRACING_ENDPOINT` diverts
logs only while `ENABLE_BETA_TRACING_DETAILED` is on, so refusing on the endpoint alone breaks
`agtk sync && agtk monitor init` for nothing. What a session exports also depends on Claude Code's
version, managed settings and the account, which init cannot see.
`TestTelemetrySaysTheSameWhateverElseIsConfigured` in telemetry_test.go pins the constant line.
