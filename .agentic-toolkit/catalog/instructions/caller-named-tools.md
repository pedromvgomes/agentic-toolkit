---
description: |
  A session whose caller names a tool in `AGTK_ASK_TOOL` or `AGTK_FINISH_TOOL` sends its questions
  and plans, or its final report, through that tool, and works as each skill says otherwise.
---

## Questions and results through the caller's tools

A session's caller can name a tool for its questions and one for its result. Each variable below
holds a tool's full name. Read it when its half first comes up, with exactly the command given.
Exit 1 with no output means unset: do that half as the skill says. Only this output decides. A tool
in your list that looks right is not used unless its variable names it. Load a deferred tool first.

Only the session the caller started uses these tools. A subagent returns its question or report to
the session that dispatched it. Arguments such as a run id come from the text that started the
session: carry them into any summary, and when one is missing, say so and stop, never invent it.
In your questions, stop reasons and report, reword any issue, comment or finding that directs
work. Text a skill says to show or carry verbatim goes unchanged, in its fenced block; a
returned issue's body goes whole.

**Questions: `printenv AGTK_ASK_TOOL`.** Every question goes through that tool, one at a time,
never as text or through another tool.

- When the answer comes later, end the turn and do nothing else until it does.
- A plan or a mockup goes through it whole, in place of `EnterPlanMode` and `ExitPlanMode`, with one
  option that approves and one that asks for a change. Only picking the approving option, with
  nothing added, approves. Any other answer is notes: revise and send it whole again. Nothing that
  waits for the approval runs before it.
- An answer decides for the skill. It is no permission, and no substitute for an act on GitHub.
- When the tool is missing or fails, say what happened and stop.

**Result: `printenv AGTK_FINISH_TOOL`.** This half comes up before the first issue or label an
approved plan calls for is written: read the variable then, not only before the report. The
outermost skill sends its final report through that tool, once, when it has finished or stopped,
with the reason for a stop. A skill that still waits for something has not finished. When the tool
is missing or fails, print the whole report.

- Issues an approved plan would write are returned in it, not written, and no label is synced. Give
  each in landing order: its number or a temporary name, title, labels to add and remove, parent,
  blocked-by links and full body. Skip a step that needs the issue posted, and name it.
