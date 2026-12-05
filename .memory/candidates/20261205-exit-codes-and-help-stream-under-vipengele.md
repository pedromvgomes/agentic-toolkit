---
about: "Exit codes and help stream hooks and skills read, as they hold on the vipengele cli App: usage error is 2 everywhere except guard footers, pr wait action needed is 8"
saw:
  - source/toolkit/internal/cli/guard.go
  - source/toolkit/internal/cli/prwait.go
  - source/toolkit/internal/prwait/prwait.go
  - source/toolkit/internal/cli/tests/exit_codes_test.go
  - source/toolkit/internal/cli/tests/help_probes_test.go
  - docs/adr/0036-exit-code-2-means-a-usage-error-except-for-a-hook.md
  - docs/adr/0029-a-pull-request-is-waited-on-by-agtk-not-by-the-session.md
  - definitions/skills/implement-backlog-item/SKILL.md
  - definitions/skills/merge-dependabot/SKILL.md
  - definitions/hooks/no-authoring-footers-claude-pre-tool-use.yaml
  - definitions/hooks/cloud-init-claude-session-start.yaml
targets: agtk-exit-codes-and-help-stream-are-read-by-hooks-and-skills
verdict: now-false
---
The note's codes are wrong; its structure (callers grep help, hooks pass status through) still holds.
Re-checked against the code on the vipengele-cli branch.

**Exit codes now**

- The library reserves 2 for a usage error (bad flag, wrong argument count, unknown command). A
  command returns 2 of its own only if it carries `spec.ExitsTwo` (ADR 0036). Test:
  `TestAMalformedCommandLineExitsWithTheUsageErrorCode`, `usageErrorExit = 2`
  (`cli/tests/exit_codes_test.go`, `cli/tests/binary_test.go`). Usage errors write nothing to stdout.
- `guard footers` is the one opt-in: annotations `spec.ExitsTwo`, `spec.SkipConfig`,
  `spec.SkipUpdateCheck`, and `Run` wraps everything in `spec.Coded(GuardFootersExitCode, err)`
  with `GuardFootersExitCode = 2` (`cli/guard.go:22`, `:49-64`). So a denial, a read failure and a
  usage error all exit 2 and all block the PreToolUse hook. The old "1 = the guard itself broke"
  is gone: nothing distinguishes them, and ADR 0036 says nothing needs to.
- `pr wait`: action needed is `ExitActionNeeded = 8` (`prwait/prwait.go:187`); 0,3,4,5,6,7 are
  unchanged; 1 is still a command that never started waiting (malformed PR reference,
  `TestPRWaitRefusesAnArgumentThatIsNotAPullRequest`). `codedExit` in `cli/prwait.go:38-47` carries
  the verdict code to the App. ADR 0029 holds the old table; ADR 0036 amends it. A skill rendered
  before the change reads a usage error as "act".
- Everything else that fails exits 1. Report-then-fail commands return `spec.Coded(1,
  spec.Reported(err))` (status drift `cli/status.go:50`, memory sentinels `cli/memory.go:70-79`,
  cloud init `cli/cloud.go:66`).
- `update --check` newer exists: 10, `updatecmd.ExitUpdateAvailable` in the update library (v0.2.0,
  `updatecmd/updatecmd.go:17`); pinned by `TestUpdateCheckExitsTenWhenANewerReleaseExistsAndZeroWhenUpToDate`
  (`cli/tests/update_config_test.go:203`). A development build refuses with 1.

**Help**

- `--help` output is read from stdout: `help_probes_test.go` asserts `res.Stdout` for the
  `backlog verify|state|closes` usage lines and for `pr wait`; cloud init's probe reads
  `Stdout+Stderr`, so either stream works there. Usage errors leave stdout empty.
- Skills now probe `agtk pr wait --help 2>/dev/null | grep -qF '8  action needed:'`
  (`implement-backlog-item/SKILL.md:146`, `merge-dependabot/SKILL.md:108`), pinned by
  `TestPRWaitHelpListsExit8AsActionNeeded` with `prWaitExit8Probe` (`help_probes_test.go`). The
  `8  action needed:` line is what tells a binary that moved action needed to 8 from one that did not;
  `testdata/help-probes.txt` lists every `agtk <cmd>` a skill or hook probes.
- Hook pointers: footers hook `no-authoring-footers-claude-pre-tool-use.yaml:15` still
  `--help >/dev/null 2>&1 || exit 0`; cloud-init hook `:24` still greps `--render`.

Not re-verified: which stream the library itself sends help to when stdout is not a terminal; the
tests only prove stdout for these commands run through a pipe.
