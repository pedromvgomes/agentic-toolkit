---
name: hook-commands-need-no-bash-grant
kind: gotcha
description: A hook's handler.command is run by the harness, not the model, so it needs no Bash(...) allow entry; only agtk commands an agent itself issues do.
anchors:
  - path: .agentic-toolkit/catalog/hooks/cloud-init-claude-session-start.yaml
    blob: 8238d186e142
  - path: .agentic-toolkit/catalog/settings/*.yaml
    matches:
      - path: .agentic-toolkit/catalog/settings/feature-flow-model.yaml
        blob: 4e306178fea9
      - path: .agentic-toolkit/catalog/settings/memory-permissions.yaml
        blob: 0a687f250bde
      - path: .agentic-toolkit/catalog/settings/no-attribution.yaml
        blob: 1ad9b296f12a
      - path: .agentic-toolkit/catalog/settings/output-style-concise.yaml
        blob: 2aacee0cef77
      - path: .agentic-toolkit/catalog/settings/skill-permissions.yaml
        blob: 279abe255d08
  - path: source/toolkit/internal/cli/tests/default_stack_render_test.go
    blob: 6d02879986b3
confidence: suspect
---

`.agentic-toolkit/catalog/hooks/cloud-init-claude-session-start.yaml:29` runs `agtk cloud init`
directly, with no `--render`, yet no `.agentic-toolkit/catalog/settings/*.yaml` carries a
`Bash(agtk cloud ...)` grant: the only "cloud" in that directory is a comment at
`no-attribution.yaml:8`. The `agtk` subcommands an agent runs via Bash without a prompt do have an
entry (`memory-permissions.yaml:7-12`, `skill-permissions.yaml:11-29`), and
`TestPreApprovedPermissionsNameCommandsThatExist`
(`source/toolkit/internal/cli/tests/default_stack_render_test.go:283`) checks only those.

The inferred reason is that a hook command is a fixed shell string run by Claude Code's hook
runner, not a tool call subject to the allow/deny prompt. That is Claude Code behaviour and is
not established by anything in this repo, hence `suspect`: confirm against Claude Code's hook
documentation before relying on it.
