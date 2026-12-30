---
name: agtk-exit-codes-and-help-stream-are-read-by-hooks-and-skills
kind: invariant
description: "Hooks and skills branch on agtk's exit codes and grep its --help on stdout: usage error is 2 everywhere except guard footers (also 2 by opt-in), pr wait action needed is 8 and question open 9, update --check newer is 10."
anchors:
  - path: source/toolkit/internal/cli/guard.go
    blob: 13637e196db9
  - path: source/toolkit/internal/prwait/prwait.go
    blob: 7ab30ae1407f
  - path: source/toolkit/internal/cli/tests/exit_codes_test.go
    blob: 26ddbb39beb3
  - path: source/toolkit/internal/cli/tests/help_probes_test.go
    blob: cfc88b9269bc
  - path: docs/adr/0036-exit-code-2-means-a-usage-error-except-for-a-hook.md
    blob: 691f6edce6e7
  - path: docs/adr/0029-a-pull-request-is-waited-on-by-agtk-not-by-the-session.md
    blob: 0fdccb5c6085
  - path: .agentic-toolkit/catalog/skills/implement-backlog-item/SKILL.md
    blob: d4271830438f
  - path: .agentic-toolkit/catalog/skills/merge-dependabot/SKILL.md
    blob: 2453dbcb644a
  - path: .agentic-toolkit/catalog/hooks/no-authoring-footers-claude-pre-tool-use.yaml
    blob: fb0e3220fc83
  - path: .agentic-toolkit/catalog/hooks/cloud-init-claude-session-start.yaml
    blob: 8238d186e142
confidence: suspect
---

**Exit codes**

- The library reserves 2 for a usage error; a command returns 2 itself only with `spec.ExitsTwo` (ADR 0036). Tests
  read it as `usageErrorExit = 2` (`cli/tests/binary_test.go:48`).
- `guard footers` is the one opt-in: `Run` wraps everything in `spec.Coded(GuardFootersExitCode, err)`
  (`cli/guard.go:61-63`), `GuardFootersExitCode = 2`. A denial, a read failure and a usage error all exit 2 and all
  block the PreToolUse hook; nothing distinguishes them.
- `pr wait`: action needed is `ExitActionNeeded = 8` (`prwait/prwait.go:201`); 2 is a usage error, as ADR 0029's table
  says (`:107`). A skill rendered before action needed moved to 8 reads a usage error as "act". An open owner
  question is `ExitQuestionOpen = 9` (`prwait.go:207`).
- Everything else that fails exits 1; report-then-fail commands return `spec.Coded(1, spec.Reported(err))`, see
  [[nonzero-exit-needs-a-sentinel-in-execute]].
- `update --check` with a newer release: 10, pinned by
  `TestUpdateCheckExitsTenWhenANewerReleaseExistsAndZeroWhenUpToDate` (`cli/tests/update_config_test.go:273`).

**Help is grepped**

- `help_probes_test.go` asserts `res.Stdout` for `backlog verify|state|closes`, `pr wait` and `render`.
  `testdata/help-probes.txt` lists every `agtk <cmd>` a skill or hook probes, and
  `TestEveryHelpProbeInTheDefinitionsIsListed` fails on a probe in the catalog that is not listed.
- Skills probe `agtk pr wait --help 2>/dev/null | grep -qF '8  action needed:'`
  (`implement-backlog-item/SKILL.md:157`, `merge-dependabot/SKILL.md:108`), pinned by
  `TestPRWaitHelpListsExit8AsActionNeeded`; that line tells a binary that moved action needed to 8 from one that did not.
- The footers hook runs `--help >/dev/null 2>&1 || exit 0` (`no-authoring-footers-claude-pre-tool-use.yaml:19`), so
  `guard footers --help` must exit 0. The cloud-init hook probes nothing and runs `agtk cloud init` directly
  (`cloud-init-claude-session-start.yaml:29`); `TestCloudInitHelpNamesRender` still pins `--render` in its help.

Not re-verified: which stream the library sends help to when stdout is not a terminal, and that `guard footers` is the
only `ExitsTwo` command. See [[hook-must-tolerate-an-older-agtk]] and [[help-probe-cannot-detect-a-missing-subcommand]].
