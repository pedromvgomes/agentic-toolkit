---
about: "The cloud session-start hook skips only a missing agtk; an agtk older than `cloud init` reaches the failure Note on purpose"
saw:
  - definitions/hooks/cloud-init-claude-session-start.yaml
  - source/toolkit/internal/cli/tests/cloud_init_hook_test.go
  - docs/CONSUMER-GUIDE.md
---

`definitions/hooks/cloud-init-claude-session-start.yaml` guards with `command -v agtk >/dev/null 2>&1 || exit 0` and runs `agtk cloud init` with no `--render`; the `--help | grep -- '--render'` probe is gone, so the notes `hook-must-tolerate-an-older-agtk` and `hook-commands-need-no-bash-grant` that describe that probe at this hook are out of date for it.

An agtk without `cloud init` is not skipped: it sets no identity, so the hook reports its unknown-command error in the `Note:` line. `TestTheCloudInitHookReportsAFailureAndStaysOpen` in `source/toolkit/internal/cli/tests/cloud_init_hook_test.go` covers the fail-open Note, `TestTheCloudInitHookIsSilentWithoutAnAgtk` the missing binary, and `cloudInitHook` in the same file fails when the hook command contains `--render`.

`agtk cloud init --render` stays a command (run by hand or from a setup script); `source/toolkit/internal/cli/tests/testdata/help-probes.txt` still lists its `--help` because a hook rendered from an older pin of the default stack still greps it. `docs/CONSUMER-GUIDE.md` (cloud recipe) says the hook renders nothing.
