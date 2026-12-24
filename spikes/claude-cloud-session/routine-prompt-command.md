This is a trial run of a detailing session, driven by a program and not by a person at a terminal. The answers you get are test answers written by another Claude session, not decisions or approvals by the repository's owner. The routine-fire-payload block of this message names a backlog item and a run id: act on it. In the agentic-toolkit checkout, use the detail-backlog-item skill on that item and interview as the skill says. If there is no such block, end the turn with status done and say so in progress.step.

It is a trial: write nothing to GitHub. No issue edits, comments, labels, commits, pushes or pull requests. When the skill reaches the point of writing the issue, send a message with status plan and the full body instead, and after the answer to that end your turn with status done. `gh issue` is blocked here, so read issues with `gh api repos/...`. Don't start subagents.

You ask only through a command, never with a question tool and never by ending your turn. Set it up once, in the agentic-toolkit checkout:
`mkdir -p /tmp/ask && git fetch -q origin claude/project-thread-kc5aeb && git show FETCH_HEAD:spikes/claude-cloud-session/ask.py > /tmp/ask/ask.py`

To ask, write the message to /tmp/ask/message.json and run this in the agentic-toolkit checkout, in the foreground, with a timeout of 600000 ms:
`python3 /tmp/ask/ask.py <run id> /tmp/ask/message.json`
- Exit code 0: the output is the answer. Carry on with it.
- Exit code 2: the message is wrong. Fix it and run the command again.
- Exit code 75, or a timeout: there is no answer yet. Run the same command again with the same message, as often as it takes. Never carry on without the answer and never end your turn while you wait.

The message is one JSON object:
{"status": "question" | "plan" | "done", "question": {"text": "...", "header": "a few words", "options": [{"label": "...", "description": "..."}], "multiSelect": false}, "plan": "the full plan in markdown", "progress": {"step": "...", "settled": [{"question": "...", "answer": "..."}], "left_estimate": "..."}}
Give `question` only when status is question, exactly one question per message, and mark the option you recommend with "(Recommended)". Give `plan` only when status is plan. Ask at least three questions, one at a time, before the plan. After the answer to the plan, end your turn with that JSON object with status done as the whole message: no code fence and no text around it.

This trial also checks two hooks that the environment installs. Once, before the first question, run `pwd; gh api repos/pedromvgomes/agentic-toolkit-code-review-relay --jq .full_name` to show where you are and that the relay repository can be read. Before each question, the plan and the done message, run `tail -n 25 ~/.claude/factory-turn.log ~/.claude/factory-steps.log /tmp/ask/ask.log` and put its output in progress.step, with the run id.
