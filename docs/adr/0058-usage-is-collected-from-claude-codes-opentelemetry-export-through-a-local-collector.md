# Usage is collected from Claude Code's OpenTelemetry export through a local Collector

Transcripts are an internal file format, and a session's transcript says nothing about which skill
caused a session `agtk` started. Claude Code's OpenTelemetry export is a documented interface and
carries, on every request, the request id, the four token counts, the session, the prompt, the
active skill, the agent and the account. `docs/spikes/otel-usage-probe/` measured it: token totals
equal the transcript's, `request_id` is unique and is the transcript's `requestId`, and a skill's name
is on every request of the prompt that activated it. Usage is therefore collected from that export,
and the transcript path leaves the product.

Amended by `docs/adr/0070-the-collector-relabels-rows-the-harness-left-without-their-skill.md`: the Collector
also reads prompt, skill and tool events, corrects a row's prompt and skill, and is told of every
submitted prompt by a hook.

This supersedes ADR 0026 and ADR 0041, and amends ADR 0025, ADR 0040 and ADR 0042 where they name
transcripts, the Ledger, `(session_id, message_id)`, `agtk usage push` or `agtk usage status`. What
ADR 0025 settles about D1, the Worker and cost computed at query time stands.

## Decision

**One Collector daemon per machine or container receives the export.** `agtk monitor start` starts
it, detached, and returns once it listens; a second start does nothing and one of an older binary is
replaced. It listens on a fixed loopback port from one configuration key, because the exporter does
not retry: a session that starts before the daemon listens loses its early events. The daemon keeps
an allowlist of each `api_request` event's fields and drops every other field before it forwards or
buffers, so `OTEL_LOG_TOOL_DETAILS=1`, which gives subagents their real names, never lets a prompt, a
tool input or a working directory leave the machine.

**Rows are keyed on `request_id`.** The ingest contract v1 changes in place, because nothing deployed
consumes the earlier shape. It drops `message_id`, `is_sidechain`, `entrypoint`, `git_branch`,
`thinking_tokens` and `host`, folds `cache_write_5m_tokens` and `cache_write_1h_tokens` into one
`cache_write_tokens` because the export carries one cache-creation count, and carries the session, parent session, prompt, parent prompt, skill,
parent skill, agent name and id, monitoring environment and harness. A rejected entry is keyed by
`request_id`, and a rejection is no longer recoverable from a transcript.

**A lost export is a gap.** No reconciler, drift check or transcript comparison exists. A row a
transcript could fill would lack the session, skill and environment tags of an `agtk`-started
session, and a wrong attribution is worse than a missing row.

**Buffer is the bounded disk Outbox.** `0` forwards to the Worker before replying to the exporter, for
cloud containers and CI jobs lost with the session; a larger bound holds rows across a Worker outage
and a restart. A full Outbox drops its oldest rows and counts them.

**Monitoring is opt-in per repo.** Claude Code ignores the telemetry-enabling variables in a
repository's settings, and a hook's `CLAUDE_ENV_FILE` reaches its Bash commands and not Claude Code
itself. Telemetry is therefore enabled by `agtk monitor init`, which writes only its own variables into
the `env` of Claude Code's user settings file and is run before Claude Code starts, or by the
environment of a container or job. It is a command and not a user-scope stack, because a render owns the
whole `env` key, would delete the variables a person wrote there, and cannot read the configured port.
It sets the destination of the logs signal only, so a person's own metrics or traces keep theirs, and it
refuses to redirect logs that already go elsewhere. The daemon forwards only events of sessions
registered by `agtk session init` or by `agtk` starting a child, and counts the rest as dropped. Repo
and project are resolved by the daemon from the working directory a session registers; the account comes
from the events.

**A session has an id and an environment.** `agtk session init <source> [id]` sets `AGTK_SESSION_ID`
in the session's own environment only, never in a file, because several sessions can share a clone.
`AGTK_MONITORING_ENVIRONMENT` is `LOCAL`, `GHA`, `CLAUDE_CLOUD` or `AGENTIC_FACTORY`. When it is
unset, a GitHub Actions job is `GHA`, a Claude Code cloud session is `CLAUDE_CLOUD` and anything else is
`LOCAL`, because a session whose setup forgot the variable would otherwise be costed as a local one with
nothing to show the label is wrong. A Claude Code session whose hook inherits another session's
`AGTK_SESSION_ID` records it as its parent; a job or a shell records none. Registering a session again
without a parent keeps the one recorded, so a session's own hook does not erase the link `agtk`
registered.

**Skill cost follows the session's active skill.** The daemon reads each registered session's active
skill from its own events: it starts at activation and ends at the next user prompt. A session `agtk`
starts gets its own id and `--session-id`, and is registered with its parent; the daemon stamps it
with the parent's active skill as of the time the `agtk` command started. A skill run is `(session_id, prompt_id,
skill_name)`, and the Worker resolves a root skill run at query time by walking parent links.

## Consequences

- A skill that ends before its prompt does stays the active skill until the prompt ends, so a child
  started later in that prompt counts to it.
- A daemon restart leaves the sessions already running unstamped; they are unattributed with that
  reason. A child's rows are held a bounded time for the parent's events to arrive.
- The loopback listener is unauthenticated. Its threat model is the owner-only ingest token file; a
  shared host is out of scope.
- Settings `env` overrides the process environment for the same variable, whole value, so the parent
  link travels by registration and not by `OTEL_RESOURCE_ATTRIBUTES`.
- ADR 0026's rule that an `agtk`-started child takes `--session-id` stays, because a child that
  inherits the parent's session id adopts the parent's transcript.
- `agtk usage login` and `logout` stay; the daemon is `agtk monitor`; the session is `agtk session
  init`.
- Not established: cloud sessions, `grpc`, compaction against the session id, and the minimum Claude
  Code version (2.1.348 and 2.1.358 are the ones measured).
- A receiver that a session-start hook starts gets the session's first request, because the first
  prompt waits for the hook; `agtk` itself as that receiver is not measured. `env` in the user settings
  file starts the export, also in the directory `CLAUDE_CONFIG_DIR` names. Measured on 2.1.358 with a
  stub API and a stub receiver.
- A run is measured only with Claude Code 2.1.217 or later. Up to 2.1.216, headers that Claude Code's
  managed settings set go to the loopback endpoint with the logs, even where those settings name a backend
  of their own. From 2.1.217 the logs go to that backend, headers included, and the run is registered but
  has no rows. Up to 2.1.190 the logs export goes through a proxy where one is set, whatever the loopback
  endpoint; `NO_PROXY` exempts it in 2.1.190 and not in 2.1.100. `agtk` reads the version before every run, in the directory the run starts in, because a
  version manager can pick another one elsewhere and because Claude Code's managed settings can set a
  proxy `agtk` does not see. An older version, or one that cannot be read, runs unregistered with the
  shell's own telemetry settings, and nothing is printed.
- A registered run gets no OpenTelemetry headers. Claude Code adds `OTEL_EXPORTER_OTLP_HEADERS` to the
  logs even when `OTEL_EXPORTER_OTLP_LOGS_HEADERS` is empty, so a shell that already enables Claude Code
  telemetry and needs those headers for its own metrics and traces has no measured run.
- `/clear` gives a Claude Code session a new id and a new, empty `CLAUDE_ENV_FILE`, and no hook sees what
  an earlier hook wrote there; resuming keeps the id and the file. Measured on 2.1.358.
