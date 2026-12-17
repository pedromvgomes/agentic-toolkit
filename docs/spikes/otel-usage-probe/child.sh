#!/bin/sh
# Stand-in for agtk launching a claude session: tags the child with the parent's session id
# (empty outside a session) and the monitoring environment, and points it at the endpoint
# handed to the parent in AGTK_OTLP_ENDPOINT.
set -eu
: "${AGTK_OTLP_ENDPOINT:?}"
env CLAUDE_CODE_ENABLE_TELEMETRY=1 OTEL_LOGS_EXPORTER=otlp OTEL_METRICS_EXPORTER=otlp \
  OTEL_EXPORTER_OTLP_PROTOCOL=http/json OTEL_EXPORTER_OTLP_ENDPOINT="$AGTK_OTLP_ENDPOINT" \
  OTEL_LOGS_EXPORT_INTERVAL=1000 \
  OTEL_RESOURCE_ATTRIBUTES="agtk_parent_session=${CLAUDE_CODE_SESSION_ID:-},agtk_monitoring_environment=${AGTK_MONITORING_ENVIRONMENT:-LOCAL},agtk_run_id=${AGTK_RUN_ID:-}" \
  claude -p "Reply with the word child" --model haiku --output-format json </dev/null
