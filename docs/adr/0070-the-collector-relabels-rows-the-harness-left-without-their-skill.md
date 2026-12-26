# The Collector relabels rows the harness left without their skill

Amends `docs/adr/0058-usage-is-collected-from-claude-codes-opentelemetry-export-through-a-local-collector.md`.

A skill's cost is everything it causes, but Claude Code's own labels lose part of it. When work left in
the background finishes, Claude Code writes a **Wake-up** into the session: a new prompt id, with no
skill. All the work after it is unlabelled, and skills that dispatch background agents do most of their
work there. Measured on Claude Code 2.1.358:

- A wake-up emits a `user_prompt` event with no attribute that tells it from a typed one.
- The `UserPromptSubmit` hook receives the same `prompt_id` the telemetry carries. A wake-up's text starts
  with `<task-notification>` and names the `tool_use_id` that started the work, which `tool_decision` and
  `tool_result` events carry beside their `prompt.id`.
- A subagent still running when a new prompt arrives keeps its skill's name but takes the new prompt's
  id, so one skill run would split in two.
- `agent_classifier` requests carry no skill, even inside a skill's prompt.
- After the main agent activates a nested skill, every later request of the prompt carries the nested
  skill's name.
- A skill activated inside a subagent emits `skill_activated` with that subagent's `agent_id` and the
  shared `prompt.id`. No later request of that subagent or of the main agent then carries a skill.
- Every `tool_decision`, `tool_result` and `api_request` event of a subagent that another subagent started,
  in the foreground or the background, carries the starting one's `agent_id` as `parent_agent_id`. A
  subagent the main agent started has none.
- An `api_request` event is stamped when the request ends and carries `duration_ms`. A subagent's first
  request begins 12 to 40 milliseconds after the `Agent` call that started it. When one turn calls `Agent`
  and then `Skill`, that request begins about 110 milliseconds before the skill is activated; in the
  other order the activation comes first.
- No event of a subagent names the `Agent` call that started it.
- The requests of a subagent started by one that activated a skill carry that skill's name. Those after a
  wake-up carry none.
- A receiver that delays its reply by 8 seconds received 1 of a session's 4 requests, because the
  exporter waits for the reply and the session exits first.

## Decision

**A hook reports wake-ups, and nothing else.** On every prompt `agtk session prompt` reads the hook's
input and, for a wake-up only, sends the session id, the prompt id and the tool use id to the Collector.
The text never leaves the hook. It is the one exception to reading skills from telemetry alone.

**The Collector corrects a row before it leaves.** Work belongs to whoever started it, so the Collector
follows it back step by step: from a subagent to the agent that started it, at the time the subagent's first
request began, and from a wake-up to the agent whose call started the background work, at the time of the
call. A subagent with no known parent was started by the main agent. It was started in the prompt that was
open at that time, because its first request can name one that arrived while the request ran; the prompt
its events name counts only when no open one is known. The row takes the prompt where that
ends, so its `prompt_id` can differ from the transcript's. A row with no skill takes the latest one
activated by the agent of the first step that has one, at or before the time of that step; the main agent's
activations count within their prompt. An activation of unknown name means no skill.

**What the Collector keeps to do this never leaves memory.** It reads ids, times and the skill name from
`user_prompt`, `skill_activated`, `tool_decision` and `tool_result`, and drops everything else. The
`parent_agent_id` of these and of `api_request` is never part of a row, nor is the `duration_ms` of
`api_request`, which says when a request began.

**A child's rows are answered at once and held in memory for ten seconds after its registration.** By
then the parent's events, exported every five seconds by default, have arrived. Holding them applies at
an Outbox bound of 0 too, and shutting down stamps and forwards what is held.

**`agtk` registers a session it starts only when it runs in one with `AGTK_SESSION_ID`.** The variable
exists only where a repo opted in, so a review in any other repo sends nothing. The child takes its own
`--session-id` whether or not the registration succeeds; the telemetry settings follow a success.

## Considered options

- **Leave work after a wake-up unattributed.** Nothing is ever charged to the wrong skill, but every skill
  that works through background agents looks far cheaper than it is.
- **Infer a wake-up from timing**, as a prompt just after `subagent_completed`. A person who types at that
  moment is charged to the skill, and it relies on undocumented event order.
- **Delay the reply to the exporter until the parent's skill is known.** It loses rows, as measured.
- **Take a subagent's first event as its start.** That event comes when its first request ends, seconds
  after the launch, so a prompt or a skill that arrives meanwhile is charged with work it did not start.
- **Register every session `agtk` starts.** It would send the repo name and account of repos that never
  opted in.

## Consequences

- The usage stack has to render the hook. Without it, work after a wake-up is unattributed.
- An export interval above ten seconds leaves a session's children unattributed.
- `agtk` run from a plain terminal is not measured, even in a repo that opted in.
- A daemon that is killed loses up to ten seconds of a child's rows. One that restarts forgets prompts,
  skills and stamps, so running sessions are unattributed until their next prompt.
- A prompt or an activation in the milliseconds between an `Agent` call and the subagent's first request
  counts as what started the subagent. Without `duration_ms` that gap is the whole of the request.
- A session `agtk` starts from a subagent is stamped as if the main agent had started it at that time: its
  registration names no agent.
- Two skills a person asks for in one prompt nest: the second counts to the first.
