---
name: hook-must-tolerate-an-older-agtk
kind: gotcha
description: A rendered hook that calls an agtk subcommand must probe that the subcommand exists, because the installed binary can be older than the catalog ref that rendered the hook.
anchors:
  - path: definitions/hooks/no-authoring-footers-claude-pre-tool-use.yaml
    blob: 2d3e57947d13
  - path: definitions/hooks/cloud-init-claude-session-start.yaml
    blob: 01c3680b0eeb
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

`definitions/hooks/cloud-init-claude-session-start.yaml:24` is the stricter form of the same
rule: `agtk cloud init --help 2>&1 | grep -q -- '--render' || exit 0`. Its comment at `:20-23`
gives the reason an exit-status probe is not enough there: a binary without `cloud init` answers
`--help` with the parent command's help and exit 0, so the probe greps for the flag the hook
needs. See [[help-probe-cannot-detect-a-missing-subcommand]].
