---
description: |
  Rendered agtk output is regenerated, not committed. Determine the repo's policy from
  what git already tracks or ignores before asking, and anchor the .gitignore block to
  the repo root.
---

## Rendered output stays out of git

`agtk render` and `agtk sync` write `.claude/`, `CLAUDE.md`, `.agents/`, `AGENTS.md`, `.codex/` and
`.mcp.json` into the repo. Committing them puts a rendered diff in every unrelated PR; ignoring them
loses the agent configuration to a `git clean`. The default policy: **commit the inputs, ignore the
outputs.**

- `.agentic-toolkit/manifest.yaml` and `.agentic-toolkit/lock.yaml` are committed: the source of
  truth, and what makes a regeneration reproducible.
- `.gitignore` is committed; it is never one of the ignored files.
- Rendered output is gitignored and regenerated with `agtk render` (`agtk sync` when a remote source
  also needs refreshing). Never hand-commit a rendered file to "fix" it, and never edit one: the next
  render overwrites it, so change the source definition.

The ignore block, comment included:

```gitignore
# Agentic-toolkit generated outputs — rendered from .agentic-toolkit/manifest.yaml (and
# the stacks it extends) on every toolkit sync. The config and lockfile are
# committed; these regenerate, so they are never committed. Anchored to the
# repo root so intentionally tracked CLAUDE.md files in subdirectories are
# unaffected.
/.claude/
/CLAUDE.md
/.mcp.json
/.codex/
/AGENTS.md
/.agents/
```

The leading `/` is load-bearing: a bare `.claude/` or `CLAUDE.md` matches at every depth and
swallows a hand-written `CLAUDE.md` in a subdirectory the repo tracks on purpose.

### Determining a repo's policy

Read it off the repo, in this order, and stop at the first signal. Ask only as a last resort.

1. `git ls-files -- .claude CLAUDE.md .agents AGENTS.md .codex .mcp.json` returns something: the repo
   commits its rendered output. Commit regenerated files alongside the config change that caused them.
2. `git check-ignore -v .claude/ CLAUDE.md .agents/ AGENTS.md .codex/ .mcp.json` (or the root
   `.gitignore`) shows them ignored: the default policy. Leave rendered files out of every commit.
3. Neither: ask the user once. If they choose the default, write the block above into the root
   `.gitignore`.

### Keeping ignored output fresh

A fresh clone has no rendered output until something runs `agtk render`. Keeping every such repo
current with a user-level `SessionStart` hook is covered by the `using-agentic-toolkit` skill.
