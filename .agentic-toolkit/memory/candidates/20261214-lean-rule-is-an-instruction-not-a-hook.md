---
about: "The lean stack delivers its write-less-code rule as a CLAUDE.md instruction, not a SessionStart/SubagentStart hook, because most subagents already load CLAUDE.md"
saw:
  - .agentic-toolkit/catalog/stacks/lean.yaml
  - .agentic-toolkit/catalog/instructions/write-less-code.md
---

`.agentic-toolkit/catalog/stacks/lean.yaml` lists `write-less-code` under `instructions:` and
the Concise style under `settings:`, and lists no hook. The rule reaches most code-writing
subagents without one: custom and general-purpose subagents load the whole CLAUDE.md hierarchy
by default. The built-in Explore, Plan and web-fetch agents skip it, and so does any subagent
whose definition sets `omitClaudeMd`
(https://code.claude.com/docs/en/sub-agents.md, "What loads at startup"). A hook could add
Explore, Plan and a custom agent with `omitClaudeMd`, so the instruction's coverage is a
default and not a guarantee. The web-fetch agent is not reliably one a hook adds: the same
page names it as an exception for hooks, and the exception's details are on a page this note
does not read.

A hook's output is not a stronger channel either. Hook context is wrapped in a system reminder
in the conversation (https://code.claude.com/docs/en/hooks.md), and CLAUDE.md is delivered as a
user message after the system prompt (https://code.claude.com/docs/en/memory.md). No settings
key or hook field reaches the system prompt, so choosing a hook for "system prompt standing"
buys nothing. An output style would, but it does not apply to subagents other than forks
(https://code.claude.com/docs/en/output-styles.md), which is why Concise carries only reply
length and the instruction carries the diff size.
