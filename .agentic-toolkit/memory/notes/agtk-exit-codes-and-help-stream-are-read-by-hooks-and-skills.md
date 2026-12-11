---
name: agtk-exit-codes-and-help-stream-are-read-by-hooks-and-skills
kind: invariant
description: "Hooks and skills branch on agtk's exit codes and grep its --help on stdout: usage error is 2 everywhere except guard footers (also 2 by opt-in), pr wait action needed is 8, update --check newer is 10."
anchors:
  - path: source/toolkit/internal/cli/guard.go
    blob: 896b7665810c
  - path: source/toolkit/internal/prwait/prwait.go
    blob: fc76e4be01d0
  - path: source/toolkit/internal/cli/tests/exit_codes_test.go
    blob: 26ddbb39beb3
  - path: source/toolkit/internal/cli/tests/help_probes_test.go
    blob: 9eef6919cf26
  - path: docs/adr/0036-exit-code-2-means-a-usage-error-except-for-a-hook.md
    blob: 691f6edce6e7
  - path: docs/adr/0029-a-pull-request-is-waited-on-by-agtk-not-by-the-session.md
    blob: f05dd6e34b96
  - path: definitions/skills/implement-backlog-item/SKILL.md
    blob: 167f3be29add
  - path: definitions/skills/merge-dependabot/SKILL.md
    blob: "852872654225"
  - path: definitions/hooks/no-authoring-footers-claude-pre-tool-use.yaml
    blob: 2d3e57947d13
  - path: definitions/hooks/cloud-init-claude-session-start.yaml
    blob: 8238d186e142
confidence: suspect
---

Re-checked against the vipengele-cli App; the earlier "usage error must exit 1" is false now. Pointers below were
taken from the explorer's re-check and only some were re-read.

**Exit codes**

- The library reserves 2 for a usage error; a command returns 2 itself only with `spec.ExitsTwo` (ADR 0036). Test:
  `TestAMalformedCommandLineExitsWithTheUsageErrorCode`, `usageErrorExit = 2` (`cli/tests/binary_test.go:31`). Usage
  errors write nothing to stdout.
- `guard footers` is the one opt-in: `spec.ExitsTwo` plus `Run` wrapping everything in
  `spec.Coded(GuardFootersExitCode, err)`, `GuardFootersExitCode = 2` (`cli/guard.go:22`). A denial, a read failure and
  a usage error all exit 2 and all block the PreToolUse hook; nothing distinguishes them.
- `pr wait`: action needed is `ExitActionNeeded = 8` (`prwait/prwait.go:188`); 0, 3-7 unchanged; 1 is a command that
  never started waiting (malformed PR reference). ADR 0029 holds the old table; ADR 0036 amends it. A skill rendered
  before the change reads a usage error as "act".
- Everything else that fails exits 1; report-then-fail commands return `spec.Coded(1, spec.Reported(err))`, see
  [[nonzero-exit-needs-a-sentinel-in-execute]].
- `update --check` with a newer release: 10, `updatecmd.ExitUpdateAvailable` in the update library, pinned by
  `TestUpdateCheckExitsTenWhenANewerReleaseExistsAndZeroWhenUpToDate`. A development build refuses with 1.

**Help is grepped**

- `--help` is read from stdout: `help_probes_test.go` asserts `res.Stdout` for `backlog verify|state|closes` and
  `pr wait`. `testdata/help-probes.txt` lists every `agtk <cmd>` a skill or
  hook probes.
- Skills probe `agtk pr wait --help 2>/dev/null | grep -qF '8  action needed:'`
  (`implement-backlog-item/SKILL.md:146`, `merge-dependabot/SKILL.md:108`), pinned by
  `TestPRWaitHelpListsExit8AsActionNeeded`; that line tells a binary that moved action needed to 8 from one that did not.
- The footers hook runs `--help >/dev/null 2>&1 || exit 0` (`no-authoring-footers-claude-pre-tool-use.yaml:15`). The
  cloud-init hook runs no `--help` probe and greps nothing (`cloud-init-claude-session-start.yaml:23-29`).
  `help-probes.txt` still lists `cloud init` and `TestCloudInitHelpNamesRender` (`help_probes_test.go:17`) still pins
  `--render` in its help, because a hook rendered from an older pin of the default stack still greps it.

Not re-verified: which stream the library sends help to when stdout is not a terminal. See
[[hook-must-tolerate-an-older-agtk]] and [[help-probe-cannot-detect-a-missing-subcommand]].
