---
name: monitor-init-refuses-rather-than-warns-per-variable
kind: rationale
description: monitor init refuses only the settings that would leak through the logs or tool details, prints one constant line otherwise, and ignores the metrics exporter; per-variable warnings were tried and replaced.
anchors:
  - path: source/toolkit/internal/monitor/telemetry.go
    blob: 325c500658f2
  - path: source/toolkit/internal/monitor/telemetry_test.go
    blob: ef77e3bb3dd2
confidence: verified
---

`refusal` (`source/toolkit/internal/monitor/telemetry.go:215-263`) refuses over foreign logs variables,
a non-empty `OTEL_EXPORTER_OTLP_HEADERS` or `_LOGS_HEADERS`, an `otelHeadersHelper` in the settings
file, and an `OTEL_LOG_TOOL_DETAILS` that is set and not on. Only when neither file nor environment
sets the last does `tracesRefusal` (`:287-296`) refuse over a traces exporter other than `none`, or
`BETA_TRACING_ENDPOINT` while `ENABLE_BETA_TRACING_DETAILED` is on, even with traces `none`: turning
tool details on would add command text there.

It does not read `OTEL_METRICS_EXPORTER`; the one output line (`:193`) states on every run where data
goes, pinned by `TestTelemetrySaysTheSameWhateverElseIsConfigured` (`telemetry_test.go:252`).

A warning or refusal per variable set was tried and replaced: each version was wrong for some setup,
and refusing on the beta endpoint alone would break `agtk sync && agtk monitor init` for nothing. What a
session exports also depends on Claude Code's version, managed settings and the account, which init
cannot see. The header behaviour it rests on is in
[[claude-code-merges-otlp-headers-differently-per-protocol]].
