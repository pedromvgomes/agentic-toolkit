---
name: allowed-tools-preapproves-and-does-not-restrict
kind: gotcha
description: A command's rendered allowed-tools only pre-approves tools in Claude Code, per its docs; an unlisted tool stays callable under the session's permissions, and Codex gets no tool list at all.
anchors:
  - path: .agentic-toolkit/catalog/commands/plan-initiative.md
    blob: 224886916a9c
  - path: source/toolkit/internal/adapters/codex/command.go
    blob: ce675e322186
  - path: source/toolkit/internal/cli/tests/initiative_flow_stack_render_test.go
    blob: aeaa90efdd58
  - path: source/toolkit/internal/cli/tests/default_stack_render_test.go
    blob: fbf56835ef08
confidence: suspect
---

`suspect` because the Claude Code half rests on its documentation, quoted by an explorer on
2026-12-24 and not re-read since (https://code.claude.com/docs/en/skills.md, "Pre-approve tools for a
skill"): "Claude can still call tools that aren't listed, under your permission settings."

If so, the domain-document scoping in `plan-initiative`
(`.agentic-toolkit/catalog/commands/plan-initiative.md:14-26`), asserted by
`assertFileGrantsReachOnlyDomainDocuments`
(`source/toolkit/internal/cli/tests/initiative_flow_stack_render_test.go:345`), bounds what runs
without a prompt, not what can run. The comment at
`source/toolkit/internal/cli/tests/default_stack_render_test.go:125-127` calls the list a
restriction; do not rely on that reading as a boundary.

Checked in this repo: `renderCommandAsSkill` (`source/toolkit/internal/adapters/codex/command.go:25-43`)
writes only name and description, so on Codex the list has no effect.
