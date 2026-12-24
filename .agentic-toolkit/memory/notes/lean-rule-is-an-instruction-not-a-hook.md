---
name: lean-rule-is-an-instruction-not-a-hook
kind: rationale
description: The lean stack ships its write-less-code rule as an instruction rather than a session hook because most subagents load CLAUDE.md anyway and a hook's output is no stronger a channel.
anchors:
  - path: .agentic-toolkit/catalog/stacks/lean.yaml
    blob: 95041eee60c5
  - path: .agentic-toolkit/catalog/instructions/write-less-code.md
    blob: 57228d7355e6
confidence: suspect
---

`.agentic-toolkit/catalog/stacks/lean.yaml:8-14` lists `write-less-code` under `instructions:` and
the Concise style under `settings:`, and lists no hook.

The reasons are Claude Code behaviour, taken from its documentation and not checkable in this repo,
hence `suspect`:

- Custom and general-purpose subagents load CLAUDE.md by default; built-in Explore and Plan agents,
  and a subagent setting `omitClaudeMd`, do not
  (https://code.claude.com/docs/en/sub-agents.md, "What loads at startup"). So coverage is a
  default, not a guarantee.
- Hook context arrives as a system reminder in the conversation
  (https://code.claude.com/docs/en/hooks.md) and CLAUDE.md as a user message
  (https://code.claude.com/docs/en/memory.md), so a hook gains no system-prompt standing.
- An output style does reach the system prompt but does not apply to subagents other than forks
  (https://code.claude.com/docs/en/output-styles.md), which is why Concise carries only reply length
  and the instruction carries the diff size.
