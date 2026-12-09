---
about: "The cloud-init hook runs no `--help` probe and does not grep `--render`"
saw:
  - .agentic-toolkit/catalog/hooks/cloud-init-claude-session-start.yaml
  - source/toolkit/internal/cli/tests/testdata/help-probes.txt
targets: agtk-exit-codes-and-help-stream-are-read-by-hooks-and-skills
verdict: now-false
---

The note says the cloud-init hook greps `--render` (`cloud-init-claude-session-start.yaml:24`). The hook runs no `--help` probe. `source/toolkit/internal/cli/tests/testdata/help-probes.txt` still lists `agtk cloud init --help` and `TestCloudInitHelpNamesRender` still pins `--render` in that help, because a hook rendered from an older pin of the default stack still greps it.
