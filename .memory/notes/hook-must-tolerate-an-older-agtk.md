---
name: hook-must-tolerate-an-older-agtk
kind: gotcha
description: A rendered hook that calls an agtk subcommand must decide what an older binary without it does, because the installed agtk can be older than the catalog ref that rendered the hook.
anchors:
  - path: definitions/hooks/no-authoring-footers-claude-pre-tool-use.yaml
    blob: 2d3e57947d13
  - path: definitions/hooks/cloud-init-claude-session-start.yaml
    blob: 8238d186e142
  - path: source/toolkit/internal/cli/tests/cloud_init_hook_test.go
    blob: f9184b383e17
confidence: verified
---

Hooks come from whatever catalog ref a consumer renders; the `agtk` on PATH is whatever they last
installed. `command -v agtk` covers only an absent binary. An older binary lacking the subcommand
exits 1 with an unknown-command error, which on a `PreToolUse` hook for `Bash` would surface as a
hook error on every Bash call.

`definitions/hooks/no-authoring-footers-claude-pre-tool-use.yaml:15` therefore runs
`agtk guard footers --help >/dev/null 2>&1 || exit 0` first (its own comment explains why), which
also covers a missing binary (127), and only then runs the real call at `:16` so its exit status
propagates (exit 2 still blocks).

`definitions/hooks/cloud-init-claude-session-start.yaml` makes the opposite choice on purpose. It
has no capability probe: it guards only with `command -v agtk >/dev/null 2>&1 || exit 0` (`:23`), so
a missing binary is silent, and runs `agtk cloud init` (`:29`). An agtk without `cloud init` sets no
identity, so it is allowed to reach the `Note:` failure message (`:30`) with its unknown-command
error rather than be skipped (comment `:20-22`). A `SessionStart` hook that fails open and says so
is safe here; a `PreToolUse` hook is not. Pinned by `TestTheCloudInitHookReportsAFailureAndStaysOpen`
and `TestTheCloudInitHookIsSilentWithoutAnAgtk` in
`source/toolkit/internal/cli/tests/cloud_init_hook_test.go`. See
[[help-probe-cannot-detect-a-missing-subcommand]].
