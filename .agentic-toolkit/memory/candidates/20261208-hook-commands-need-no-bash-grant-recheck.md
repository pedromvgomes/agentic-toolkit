---
about: "The cloud-init hook still runs `agtk cloud init` directly with no Bash grant; the note's line pointers do not match it"
saw:
  - .agentic-toolkit/catalog/hooks/cloud-init-claude-session-start.yaml
  - source/toolkit/internal/cli/tests/default_stack_render_test.go
targets: hook-commands-need-no-bash-grant
verdict: still-true
---

`.agentic-toolkit/catalog/hooks/cloud-init-claude-session-start.yaml` still runs `agtk cloud init` as a fixed command with no `Bash(agtk cloud ...)` entry under `.agentic-toolkit/catalog/settings/`, so the claim holds. Only the pointers differ: the command sits on a different line than the note's `:24` and `:30`, and it carries no `--render`.
