---
name: hook-commands-need-no-bash-grant
kind: gotcha
description: A hook's handler.command is run by the harness, not the model, so it needs no Bash(...) allow entry; only agtk commands an agent itself issues do.
anchors:
  - path: definitions/hooks/cloud-init-claude-session-start.yaml
    blob: 8238d186e142
  - path: definitions/settings/memory-permissions.yaml
    blob: 0a687f250bde
  - path: definitions/settings/skill-permissions.yaml
    blob: 968b6ab22c29
  - path: source/toolkit/internal/cli/tests/default_stack_render_test.go
    blob: e76c4cc06764
confidence: suspect
---

`definitions/hooks/cloud-init-claude-session-start.yaml` runs `agtk cloud init` directly, with no `--render` (`:29`), yet no `definitions/settings/*.yaml` carries a `Bash(agtk cloud ...)` grant: the only
"cloud" in that directory is a comment at `definitions/settings/no-attribution.yaml:8`. Every
`agtk` subcommand an agent is expected to run via Bash does have an entry
(`definitions/settings/memory-permissions.yaml:7-12`,
`definitions/settings/skill-permissions.yaml:18-20`), and
`TestPreApprovedPermissionsNameCommandsThatExist`
(`source/toolkit/internal/cli/tests/default_stack_render_test.go:212`) checks only those.

The inferred reason is that a hook command is a fixed shell string run by Claude Code's hook
runner, not a tool call subject to the allow/deny prompt. That is Claude Code behaviour and is
not established by anything in this repo, hence `suspect`: confirm against Claude Code's hook
documentation before relying on it.
