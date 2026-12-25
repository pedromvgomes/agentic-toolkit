# The environment names the tools a skill asks and reports through

A session a program starts has nobody at its terminal, so a question asked there is never read. Two
environment variables, `AGTK_ASK_TOOL` and `AGTK_FINISH_TOOL`, each hold the full name of a tool. When
one is set, a shipped instruction sends every question and plan through the first and the final
report through the second. When one is unset, that half changes nothing. A skill writes the issues of
an approved plan itself, as it does in a terminal, and its report links to them.
What the tools accept, and arguments such as a run id, are the caller's: the id comes from the text
that started the session.

The caller sets the variables in an environment that only its own sessions use. In one a person also
opens sessions in, those sessions' questions would go to the caller too.

## Considered options

- **Tools named in the start text only.** Scoped to one run, but a long session's summary can drop
  the names, and the session then asks where nobody reads. A variable can be read again at any time,
  and the instruction that says to read it is loaded again with `CLAUDE.md`.
- **A session-start hook that adds the rule when the variables are set.** In a small trial it was followed
  less reliably than the instruction, and it renders for one platform only.
- **One on/off variable, with the tool names in the rule.** It ties a shipped rule to one caller and
  to the name of its connector.
- **A JSON shape the session ends each turn with.** Every skill would need a second way to end a
  turn, where a tool call leaves the skill's own steps as they are.
- **A flag on each skill.** A skill that runs another would have to pass it on, and one that forgets
  asks where nobody reads.
- **Finished issues returned in the report, for the caller to write.** It would keep GitHub writes out
  of a session nobody watches. But each step that needs an issue's number then has to be skipped or
  worded twice, the caller has to repeat what the skills already do, and the trials showed a session
  writing the issues anyway. A cloud session wrote an approved plan's issues itself and nothing was
  refused (pedromvgomes/agentic-toolkit-factory#156). That was one run: Claude Code decides each
  write, so another run can be refused.

## Consequences

- An answer that approves a plan approves writing its issues and labels, and none is written before it.
  A refused write is reported and not worked around.
- Otherwise an answer is the maintainer's decision for the skill and nothing more. It approves no permission
  prompt, and it cannot replace an act on GitHub by an account with write access: an item that is not
  trusted, a body other than the verified one or a comment from an unchecked author still stops the
  run (ADR 0028, ADR 0064).
- A plan is approved only by an answer that picks the option the skill worded as approval, with
  nothing added. An approval with a remark is a remark, and the revised plan is sent again.
- With `--unattended`, a stop that a decision alone can lift becomes a question. Every other stop keeps
  its comment and label.
