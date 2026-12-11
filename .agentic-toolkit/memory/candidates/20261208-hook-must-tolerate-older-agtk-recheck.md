---
about: "The cloud-init hook's capability probe is gone: it guards with `command -v agtk` and an agtk older than `cloud init` reaches the failure Note on purpose"
saw:
  - .agentic-toolkit/catalog/hooks/cloud-init-claude-session-start.yaml
  - source/toolkit/internal/cli/tests/cloud_init_hook_test.go
targets: hook-must-tolerate-an-older-agtk
verdict: now-false
---

The note's paragraph on `.agentic-toolkit/catalog/hooks/cloud-init-claude-session-start.yaml` says the hook runs `agtk cloud init --help 2>&1 | grep -q -- '--render' || exit 0`. That line is gone. The hook guards with `command -v agtk >/dev/null 2>&1 || exit 0` and runs `agtk cloud init` with no `--render`, so a missing binary is silent and an agtk without `cloud init` reaches the `Note:` with its unknown-command error. `TestTheCloudInitHookReportsAFailureAndStaysOpen` and `TestTheCloudInitHookIsSilentWithoutAnAgtk` in `source/toolkit/internal/cli/tests/cloud_init_hook_test.go` cover the two cases. The general claim about `no-authoring-footers-claude-pre-tool-use.yaml` is unaffected.
