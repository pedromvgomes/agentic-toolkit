---
about: "a command's rendered allowed-tools pre-approves tools and does not restrict them; Codex gets no tool list"
saw:
  - .agentic-toolkit/catalog/commands/plan-initiative.md
  - source/toolkit/internal/adapters/codex/command.go
  - source/toolkit/internal/cli/tests/initiative_flow_stack_render_test.go
---

Claude Code docs (https://code.claude.com/docs/en/skills.md, "Pre-approve tools for a skill",
read 2026-12-24): "Unlisted tools: Claude can still call tools that aren't listed, under your
permission settings." So the domain-document scoping in plan-initiative/detail-feature, asserted by
`assertFileGrantsReachOnlyDomainDocuments`, bounds what runs without a prompt, not what can run.
An unlisted MCP tool prompts (or is denied where no prompt is possible); it is not removed.
`renderCommandAsSkill` (codex/command.go) renders only name and description.
