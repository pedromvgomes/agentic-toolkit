# OpenTelemetry usage probe

Answers whether Claude Code's OpenTelemetry export can feed usage collection in place of
transcript parsing (issue #440). `receiver.py` is a throwaway OTLP receiver on 127.0.0.1 that
appends every POST to a jsonl file; `run.sh` runs one `claude -p` session against it with
telemetry on; `dump.py` flattens a capture; `compare.py` compares `api_request` events with the
session transcript by `request_id`.

Claude Code 2.1.348, macOS, local sessions on `--model haiku`, 2026-12-16. `out/` holds the raw
captures and is ignored: every record carries `user.email`, `user.id`, `user.account_id`,
`user.account_uuid` and `organization.id`.

## Run

```bash
./run.sh basic -- -p "Invoke the probe-skill skill with the Skill tool, then use the Agent tool with subagent_type probe-agent, then say done." --output-format json --permission-mode acceptEdits --allowedTools Skill Agent "Bash(echo:*)" --model haiku
python3 dump.py out/basic.jsonl
python3 compare.py out/basic.jsonl <session id>
```

`PROTO=http/protobuf` or `PROTO=grpc` selects the encoding; extra `NAME=value` words before `--`
are added to the session's environment (`OTEL_LOG_TOOL_DETAILS=1`, `OTEL_RESOURCE_ATTRIBUTES=...`).

## Findings

| Question | Result | Where |
|---|---|---|
| Encodings and paths | `http/json` posts `application/json` to `/v1/logs` and `/v1/metrics`; `http/protobuf` posts `application/x-protobuf` to the same paths. `grpc` could not be observed: the receiver speaks HTTP/1.1 only and received nothing. | local |
| `api_request` fields | `request_id`, `model`, `canonical_model`, `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_creation_tokens`, `cache_creation_5m_tokens`, `cache_creation_1h_tokens`, `cost_usd`, `cost_usd_micros`, `session.id`, `prompt.id`, `query_source`, `speed`, `effort`, `duration_ms`, `ttft_ms`, `client_request_id`, `event.timestamp`. `skill.name` appears on every request after the skill activates, in the main thread and in subagents. `agent.name` and `agent_id` appear on subagent requests. | local |
| `parent_agent_id` | Absent in every capture. The one subagent was spawned from the main thread, so a nested subagent is not established. | local |
| `request_id` as idempotency key | Unique per API request in every capture (no duplicates), and the transcript's `requestId` carries the same value, so the two sources join on it. `message.id` is not on the event. | local |
| Skill and agent names | `skill.name` is the real name (`probe-skill`, a project skill) with and without `OTEL_LOG_TOOL_DETAILS`. `agent.name` is the placeholder `custom` without it and the real name (`probe-agent`) with it; `query_source` is `agent:custom` without it. The same holds on `claude_code.cost.usage` and `claude_code.token.usage`, which also carry `skill.name`, `agent.name` and `query_source`. | local |
| Nested `claude` process | Does not inherit. The Bash tool's environment holds no `OTEL_*` variable, so a child started from a session emits nothing unless its caller sets the variables on the command. Set explicitly on the child's command (`child.sh`, a stand-in for agtk), it emits to the same receiver as its own session, and `OTEL_RESOURCE_ATTRIBUTES` carrying the parent's `CLAUDE_CODE_SESSION_ID`, a monitoring environment and a run id appears on its events. Custom variables such as `AGTK_OTLP_ENDPOINT` and `CLAUDE_CODE_SESSION_ID` do reach the Bash tool's environment. The child's events carry no `prompt.id` or `skill.name` of the parent, so tying them to a skill is a join on the parent session and the time the skill was active. `agtk code-review` itself was not run. | local |
| `OTEL_RESOURCE_ATTRIBUTES` | Set on the parent, `skill_run_id` appears in the resource and also as an attribute on every event of that session, including `api_request`. | local |
| Session variable from a hook | A SessionStart hook can export a variable to every later Bash command of its own session, including subagents' and resumed sessions', by appending `export NAME=value` to the file named in `CLAUDE_ENV_FILE` (set only for that hook). Two concurrent sessions in one directory each saw their own value. The variable is not visible to the `claude` process itself, so it cannot be an OTel resource attribute of that session. See `envfile-test/`. | local |
| Hooks | `SessionStart`, `UserPromptSubmit`, `PreToolUse`/`PostToolUse` (with `tool_input.skill` for the Skill tool), `SubagentStart`/`SubagentStop` (with `agent_id` and `agent_type`), `Stop` and `SessionEnd` fire in a `-p` session; tool hooks inside a subagent carry its `agent_id`. A slash command fires only `UserPromptSubmit` with the prompt text. No hook marks the end of a skill. See `hooks-test/`. | local |
| Skill scope in OTel | `skill_activated` fires for the Skill tool (`claude-proactive`) and a slash command (`user-slash`), with the placeholder `custom_skill` as its `skill.name`; `api_request` carries the real name on every request of that `prompt.id` after activation and none on the next prompt. | local |
| Telemetry from settings | `env` in project `.claude/settings.json` and `.claude/settings.local.json` did not start telemetry; the same block through `--settings` did, and `OTEL_RESOURCE_ATTRIBUTES` in project settings was applied. Claude Code's documentation lists the exporter, endpoint and content variables as ignored in project and local settings, and honoured from the shell, user settings and managed settings. User-scope settings were not run here. | local |
| `env` precedence | A settings `env` value replaced the same variable set in the process environment, whole value: `OTEL_RESOURCE_ATTRIBUTES=from_process=1` did not appear when settings set `from_settings=1`. | local |
| Tokens against the transcript | Exact: 6 of 6 requests present on both sides, totals `[input 14, output 1267, cache read 159798, cache write 50523]` on both. Subagent requests are in the subagent transcript and carry the same `request_id`. | local |
| `cost_usd` | Exported per request, with `cost_usd_micros`; `cost.usage` sums it. Compared against the price table in use: not established. | local |
| Receiver down | Exports are not retried. With the receiver absent for the first 25 s of a 49 s session, the request made at the start never arrived; the final flush at exit delivered the events still queued (one of two requests). | local |
| Privacy fields | By default `user_prompt.prompt` and `assistant_response.response` are `<REDACTED>` (lengths only). Every event carries `user.email`, `user.id`, `user.account_id`, `user.account_uuid`, `organization.id`, `terminal.type`. With `OTEL_LOG_TOOL_DETAILS=1`, `tool_result` gains `tool_input` and `tool_parameters` (command text, subagent prompt start), and `tool_decision` gains `tool_parameters`. No working directory appeared in any field. | local |

## Not established

- Cloud sessions: whether the variables can be set before launch, whether a daemon from the
  environment setup script survives into the session, and whether a `SessionStart` hook daemon
  receives the first export.
- `grpc` payloads.
- `agtk code-review` itself, and a child launched with no parent session.
- A subagent started by a subagent (`parent_agent_id`).
- Placeholder rules for user-level and plugin skills; only a project skill was run.
- User-scope settings `env` enabling telemetry (documented, not run), and a hook-started collector receiving a session's very first export.
- `/clear` and compaction against a session id exported from a `SessionStart` hook; resume re-ran the hook.
- `cost_usd` against the price table in use, and the exporter's retry behaviour past the
  session's own lifetime (the `-p` process exits and takes its queue with it).
- Interactive sessions (only `claude -p`), and sessions that crash before the exit flush.

## Recommendation

Adopt OTel as the only collector path; transcripts leave the product.

- **Source of rows.** One collector process per machine or container listens on 127.0.0.1,
  receives OTLP `api_request` events, keeps an allowlist of their fields, maps each to the ingest
  row and forwards it to the Worker. Rows are keyed on `request_id`. Token counts matched the
  transcript exactly, so nothing is lost by dropping the parser.
- **Loss.** The exporter does not retry, so the collector must be listening before the session
  starts, and a session that starts without it loses its early events. A lost export is a gap,
  not something reconstructed from a transcript, because a transcript row cannot carry the
  session, skill and environment tags of an agtk-started session. The buffer is configurable: 0
  forwards before replying to the exporter (cloud, GitHub Actions), larger holds rows on disk.
- **Session identity.** A SessionStart hook runs a command that exports `AGTK_SESSION_ID` to every
  later Bash command of that session through `CLAUDE_ENV_FILE`, per session, so concurrent
  sessions in one clone stay apart. A session agtk starts gets its own id, records the inherited
  one as its parent, and has `OTEL_*` set explicitly on its command, because nothing is
  inherited.
- **Skill attribution.** `skill.name` is on every `api_request` of a prompt after the skill
  activates (Skill tool and slash command alike) and clears at the next `user_prompt`, so the
  collector knows each session's active skill from the stream. When agtk starts a child it
  registers it with the collector, which stamps the child with the parent's active skill at that
  moment. A skill that ends mid-prompt stays active until the prompt ends.
- **Agent names.** A subagent's `agent.name` is the placeholder `custom` unless
  `OTEL_LOG_TOOL_DETAILS=1`, which also exports command text; the collector drops everything
  outside its allowlist before forwarding or buffering.
- **Repo and project.** Events carry no working directory, so the usage stack renders them (and
  the environment) into the settings `env` at render time; rendered files are regenerated on each
  checkout.
- **Not decided by the probe.** Cloud sessions, `grpc`, a hook-started collector receiving a
  session's very first export, `/clear` and compaction against `AGTK_SESSION_ID`, and the minimum
  Claude Code version (2.1.348 is the only one measured).

The ingest row is keyed on `request_id` and carries session id, parent session id, prompt id,
skill, agent name, agent id and monitoring environment.
