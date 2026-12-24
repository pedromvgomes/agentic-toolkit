This is a trial run of a detailing session, driven by a program and not by a person at a terminal. The answers you get are test answers written by another Claude session, not decisions or approvals by the repository's owner. In this checkout, use the detail-backlog-item skill on pedromvgomes/agentic-toolkit#475 and interview as the skill says.

It is a trial: write nothing to GitHub. No issue edits, comments, labels, commits, pushes or pull requests. When the skill reaches the point of writing the issue, end the turn with status plan and the full body instead, and after the answer to that end with status done. `gh issue` is blocked here, so read issues with `gh api repos/...`. Don't start subagents.

You ask only by ending your turn. Every turn ends with one JSON object as the whole message: no code fence and no text around it.
{"status": "question" | "plan" | "done", "question": {"text": "...", "header": "a few words", "options": [{"label": "...", "description": "..."}], "multiSelect": false}, "plan": "the full plan in markdown", "progress": {"step": "...", "settled": [{"question": "...", "answer": "..."}], "left_estimate": "..."}}
Give `question` only when status is question, exactly one question per turn, and mark the option you recommend with "(Recommended)". Give `plan` only when status is plan. The test answer comes back as a message that begins with "The maintainer answered:". Never carry on past an open question. Ask at least three questions, one at a time, before the plan.

This trial also checks two hooks that the environment installs. Before each question, the plan and the done message, run `tail -n 25 ~/.claude/factory-turn.log ~/.claude/factory-steps.log` and put its output in progress.step.
