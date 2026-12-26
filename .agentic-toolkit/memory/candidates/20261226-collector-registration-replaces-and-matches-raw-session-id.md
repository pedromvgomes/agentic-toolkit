---
about: "Collector session registration replaces the whole entry and matches telemetry by the exact session.id, so a prefixed or non-Claude id matches no events and a re-registration without a parent drops the parent link"
saw:
  - source/toolkit/internal/collector/sessions.go
  - source/toolkit/internal/collector/server.go
  - source/toolkit/internal/usagestate/sessions.go
  - docs/spikes/otel-usage-probe/envfile-test/.claude/settings.json
---

- `handleLogs` looks each event's `session.id` up verbatim in the table (`collector/server.go:249-266`,
  `collector/otlp.go:101`). An unregistered event is counted as `UnregisteredDrops` and never buffered.
- `handleSessions` builds a new `Session` from the body and `PutSession` replaces the entry
  (`collector/sessions.go:32-90`, `usagestate/sessions.go:57-64`): an omitted `parent_session_id`
  erases an earlier one.
- The spike's hook exports `agtk-<session_id>`
  (`docs/spikes/otel-usage-probe/envfile-test/.claude/settings.json`); registering that form would
  match no event.
- A registration is bound to the ingest token's destination and expires after 24h unseen
  (`usagestate/sessions.go:19`, `:91-118`).
