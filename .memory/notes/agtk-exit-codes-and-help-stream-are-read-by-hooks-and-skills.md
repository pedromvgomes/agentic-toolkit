---
name: agtk-exit-codes-and-help-stream-are-read-by-hooks-and-skills
kind: invariant
description: Hooks and skills branch on agtk's exit codes and grep its --help on stdout, so a usage error must keep exiting 1 (2 means denied or action needed) and help must stay on stdout; no test cross-checks the callers.
anchors:
  - path: source/toolkit/internal/cli/root.go
    blob: 0a642d934c17
  - path: source/toolkit/internal/cli/guard.go
    blob: 99f1f9cc1d44
  - path: source/toolkit/internal/prwait/prwait.go
    blob: 483fe6a14aac
  - path: source/toolkit/internal/cli/update.go
    blob: b2b0526bee75
  - path: definitions/hooks/no-authoring-footers-claude-pre-tool-use.yaml
    blob: 2d3e57947d13
  - path: definitions/hooks/cloud-init-claude-session-start.yaml
    blob: 01c3680b0eeb
  - path: definitions/skills/implement-backlog-item/SKILL.md
    blob: badaec1aa86f
  - path: docs/adr/0029-a-pull-request-is-waited-on-by-agtk-not-by-the-session.md
    blob: 07e1e6acd432
confidence: verified
---

Found while scoping a move of the CLI root onto other libraries. A CLI framework's defaults
(exit 2 for a usage error, help on stderr) would each break a caller that nothing in the test
suite exercises.

**Exit 1 is "did not start"; 2 already means something else, twice.** Every error without a
code of its own, cobra's usage errors included, ends at the final `return 1`
(`source/toolkit/internal/cli/root.go:334-335`).

- `guard footers` returns 2 for denied and 1 for "the guard itself broke"
  (`source/toolkit/internal/cli/guard.go:18-21`, mapped at `root.go:304-309`). The `PreToolUse`
  hook passes that status straight through
  (`definitions/hooks/no-authoring-footers-claude-pre-tool-use.yaml:16`), so a usage error
  exiting 2 would block the tool call as if a footer had been found.
- `pr wait` returns 2 for action needed and 3 to 7 for the other verdicts, and keeps 1 for a
  malformed argument (`source/toolkit/internal/prwait/prwait.go:172-181`,
  `docs/adr/0029-a-pull-request-is-waited-on-by-agtk-not-by-the-session.md:85-92`).
- `update --check` returns 10 when a newer version exists
  (`source/toolkit/internal/cli/update.go:20`, `root.go:329-333`).

**Help is grepped, with three different redirections.**

- `implement-backlog-item` runs `agtk backlog verify --help 2>/dev/null | grep -qF '...'`
  (`definitions/skills/implement-backlog-item/SKILL.md:222`), so the usage line has to stay on
  stdout. It matches the text and not the status (`:225`).
- The cloud-init hook runs `agtk cloud init --help 2>&1 | grep -q -- '--render'`
  (`definitions/hooks/cloud-init-claude-session-start.yaml:24`), so either stream works there,
  but the flag's name in the help text is part of the contract.
- The footers hook runs `agtk guard footers --help >/dev/null 2>&1 || exit 0`
  (`no-authoring-footers-claude-pre-tool-use.yaml:15`) and relies on exit 0.

The cloud-init hook captures `agtk cloud init --render 2>&1` and branches on the status alone
(`cloud-init-claude-session-start.yaml:30`), so that command's stream split is free to change
and its exit code is not.

Rendered hooks and skills outlive the binary they were written against, in both directions:
see [[hook-must-tolerate-an-older-agtk]] and [[help-probe-cannot-detect-a-missing-subcommand]].
For adding a new non-zero exit, see [[nonzero-exit-needs-a-sentinel-in-execute]].
