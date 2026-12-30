---
name: collector-matches-telemetry-by-the-exact-session-id
kind: gotcha
description: The Collector matches telemetry by the exact session.id and a registration replaces the stored entry, so a prefixed or non-Claude id matches no events.
anchors:
  - path: source/toolkit/internal/collector/server.go
    blob: d51999db6b85
  - path: source/toolkit/internal/collector/sessions.go
    blob: c826cd2728cd
  - path: source/toolkit/internal/usagestate/sessions.go
    blob: 3e7893ab3e63
confidence: verified
---

- `handleLogs` (`source/toolkit/internal/collector/server.go:277`) looks each event's `session.id` up
  verbatim. An unregistered event is counted as `UnregisteredDrops` (`:344`) and not buffered.
- `handleSessions` (`source/toolkit/internal/collector/sessions.go:43`) builds a new `Session` from the
  body, and `PutSession` replaces the entry. It keeps `LastEvent`, and an omitted parent of an entry
  with the same destination (`source/toolkit/internal/usagestate/sessions.go:93-99`).
- A lookup ended by `resolveTimeout` goes through `PutSessionCutShort`, which keeps the stored repo only
  when `CwdDigest` is equal and not empty (`usagestate/sessions.go:74-76`).
- The spike's hook exports `agtk-<session_id>`
  (`docs/spikes/otel-usage-probe/envfile-test/.claude/settings.json:5`); registering that form would
  match no event.
- A session unseen for `SessionIdle`, 24 hours, is evicted (`usagestate/sessions.go:22`, `:185`).

A resumed id can also arrive from another repository:
[[a-resumed-session-id-can-move-to-another-repository]].
