---
about: "Collector session registration replaces the entry except for its parent, last telemetry and source and, when the repo lookup is cut short, its identity for the same directory; telemetry is matched by the exact session.id, so a prefixed or non-Claude id matches no events"
saw:
  - source/toolkit/internal/collector/sessions.go
  - source/toolkit/internal/collector/server.go
  - source/toolkit/internal/usagestate/sessions.go
  - docs/spikes/otel-usage-probe/envfile-test/.claude/settings.json
---

- `handleLogs` (`collector/server.go`) looks each event's `session.id` up verbatim in the table. An
  unregistered event is counted as `UnregisteredDrops` and never buffered.
- `handleSessions` (`collector/sessions.go`) builds a new `Session` from the body and `PutSession`
  (`usagestate/sessions.go`) replaces the entry. An omitted `parent_session_id` keeps the parent of an
  entry with the same destination. `last_event` is kept whatever the destination, and so is an omitted `source`.
- A lookup ended by `resolveTimeout` goes through `PutSessionCutShort`, which keeps the stored repo and
  Project only when `CwdDigest` is equal and not empty. Nothing is stored for a client that gave up.
- The spike's hook exports `agtk-<session_id>`
  (`docs/spikes/otel-usage-probe/envfile-test/.claude/settings.json`); registering that form would
  match no event.
- A registration is bound to the ingest token's destination and expires after `SessionIdle` unseen
  (`usagestate/sessions.go`).
