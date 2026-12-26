---
about: "hook Bash-grant note not re-checked"
saw:
  - .agentic-toolkit/catalog/hooks/cloud-init-claude-session-start.yaml
targets: hook-commands-need-no-bash-grant
verdict: unchecked
---

The hook file was read and still runs `agtk cloud init` directly; the two stale anchors (settings
yaml and default stack render test) were not re-read.
