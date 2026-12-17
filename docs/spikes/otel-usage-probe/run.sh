#!/bin/sh
# Usage: run.sh LABEL [extra env assignments...] -- claude args...
# Starts the receiver, runs one claude -p session with telemetry on, stops the receiver.
set -eu
label=$1; shift
here=$(cd "$(dirname "$0")" && pwd)
out="$here/out"; mkdir -p "$out"
rm -f "$out/$label.jsonl"
port=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
python3 "$here/receiver.py" "$port" "$out/$label.jsonl" & rpid=$!
trap 'kill $rpid 2>/dev/null' EXIT
sleep 1
envs=""
while [ "$1" != "--" ]; do envs="$envs $1"; shift; done; shift
env CLAUDE_CODE_ENABLE_TELEMETRY=1 OTEL_LOGS_EXPORTER=otlp OTEL_METRICS_EXPORTER=otlp \
  OTEL_EXPORTER_OTLP_PROTOCOL="${PROTO:-http/json}" \
  OTEL_EXPORTER_OTLP_ENDPOINT="http://127.0.0.1:$port" \
  OTEL_LOGS_EXPORT_INTERVAL=1000 OTEL_METRIC_EXPORT_INTERVAL=2000 $envs \
  claude "$@" > "$out/$label.result.json" 2> "$out/$label.stderr" || true
sleep 4
echo "$label: $(wc -l < "$out/$label.jsonl" 2>/dev/null || echo 0) posts on port $port"
