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
- When background work finishes while a typed prompt runs, the hook fires a second time under that
  prompt's own id, with a notification that names a call made in an earlier prompt. No second
  `user_prompt` event follows. Two tasks that finish while nothing runs get a new prompt id each.
- A message a person types while a wake-up runs is delivered into it: the hook and a second `user_prompt`
  event both name the wake-up's id.
- The hook runs before the prompt's first request begins. The `user_prompt` event is stamped about 22
  milliseconds before the hook runs, for a wake-up too.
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
- When the main agent continues a finished subagent with `SendMessage` in a later prompt, the subagent's
  events keep its `agent_id`, name the new prompt and carry no skill, even with one active in the main
  agent. Each run, in the foreground or the background, ends with a `subagent_completed` event that carries
  the `agent_id` and is stamped 2 to 5 milliseconds after the run's last request ends. No event of a run
  is stamped after it. Its `duration_ms` can count from the agent's first start, so it does not tell when
  the run began.
- The requests of a subagent started by one that activated a skill carry that skill's name. Those after a
  wake-up carry none.
- A receiver that delays its reply by 8 seconds received 1 of a session's 4 requests, because the
  exporter waits for the reply and the session exits first.

## Decision

**A hook reports every prompt when it is submitted, and the first report of a prompt id is final.**
`agtk session prompt` reads the hook's input and sends the Collector the session id and the prompt id, and
the tool use id when the text is a task notification. The text never leaves the hook. The hook waits for
the Collector's answer, so a prompt is reported before its first request begins. A first report
without a tool use id says the prompt is not a wake-up, and a notification delivered into that prompt later
changes nothing. This is the one exception to reading skills from telemetry alone.

**The Collector corrects a row before it leaves.** Work belongs to whoever started it, so the Collector
follows it back step by step: from a run of a subagent to the agent that started it, at the time the run's
first request began, and from a wake-up to the agent whose call started the background work, at the time of
the call. A subagent runs once for each time it is started or continued: a run begins at its earliest event
after the latest `subagent_completed` before the work, or at its earliest event when there is none. A run
with no known parent, or whose parent was not at work then, was started by the main agent. It was started
in the prompt that was open at that time, because its first request can name one that arrived while the
request ran; the prompt its events name counts only when no open one is known. The row takes the prompt
where that ends, so its `prompt_id` can differ from the transcript's. A row with no skill takes the latest one
activated by the agent of the first step that has one, at or before the time of that step; a subagent's
activations count within their run, the main agent's within their prompt. An activation of unknown name
means no skill.

**What the Collector keeps to do this never leaves memory.** It reads ids, times and the skill name from
`user_prompt`, `skill_activated`, `tool_decision` and `tool_result`, and ids and times from
`subagent_completed`, and drops everything else. The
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
- **Report wake-ups only, and tell a notification delivered into a running prompt by event times.** A
  prompt typed by a person would send nothing. But the `user_prompt` event comes before the hook for a wake-up
  as well, so its time does not say which of the two a report is, and the rest of a typed prompt would be
  charged to an older one.
- **Delay the reply to the exporter until the parent's skill is known.** It loses rows, as measured.
- **Take a subagent's first event as its start.** That event comes when its first request ends, seconds
  after the launch, so a prompt or a skill that arrives meanwhile is charged with work it did not start.
- **Take the prompt a subagent's request names once it differs from the first one.** A subagent that
  outlives its prompt names the newer one too, so only its completion tells a continued subagent from a
  running one.
- **Register every session `agtk` starts.** It would send the repo name and account of repos that never
  opted in.

## Consequences

- The usage stack has to render the hook. Without it, work after a wake-up is unattributed.
- When the report of a typed prompt never arrived, a notification delivered into that prompt later counts
  as its first report, and the prompt's work is charged to the call it names.
- A message a person types while a wake-up runs counts to what started the wake-up: the two share one id.
- An export interval above ten seconds leaves a session's children unattributed.
- `agtk` run from a plain terminal is not measured, even in a repo that opted in, unless the terminal
  ran `agtk session init SHELL`, which opts it in.
- A daemon that is killed loses up to ten seconds of a child's rows. One that restarts forgets prompts,
  skills and stamps, so running sessions are unattributed until their next prompt.
- A prompt or an activation in the milliseconds between an `Agent` call and the subagent's first request
  counts as what started the subagent. Without `duration_ms` that gap is the whole of the request,
  and a parent that completes within it is not taken for the starter.
- When the completion of a subagent was not received, the work of a continued one stays on the prompt and
  skill of the run before.
- A nested subagent that is continued counts to the parent its events name when that parent is at work
  then, and to the main agent otherwise. Who continued it is not in the events, and what they name as the
  parent of a continued one is not measured.
- A session `agtk` starts from a subagent is stamped as if the main agent had started it at that time: its
  registration names no agent.
- Two skills a person asks for in one prompt nest: the second counts to the first.
