---
description: |
  Rendered agtk output (CLAUDE.md, AGENTS.md, .claude/, .agents/, .codex/, .mcp.json) is never edited
  or committed by hand: change the source definition and run `agtk render`. Determine a repo's
  policy from what git tracks or ignores before asking.
---

## Rendered output is regenerated, not edited or committed

`agtk render` and `agtk sync` write `.claude/`, `CLAUDE.md`, `.agents/`, `AGENTS.md`, `.codex/` and
`.mcp.json` into the repo. An edit to one is overwritten by the next render, and a committed one
puts a rendered diff in every unrelated PR. So change the source and render. `git add` a new source
file you wrote before rendering it, since `agtk` reads no local file git does not track. Never stage a
file only because `agtk` refused it: a branch can point a render at a private one.

- A new instruction is a markdown file in `.agentic-toolkit/definitions/instructions/` (or the
  manifest's `root:` equivalent); `agtk render` is enough for locally authored files, and
  `agtk sync` only when a remote stack must be refreshed.
- A change to the repo's own description (commands, layout, boundaries) is an edit to the manifest's
  `context:` file (`.agentic-toolkit/repo.md` by default), then `agtk render`.
- `.agentic-toolkit/manifest.yaml`, `lock.yaml` and `.gitignore` are committed; rendered output is
  gitignored. Never hand-commit a rendered file to "fix" it.

Policy, read off the repo and asking only as a last resort: if
`git ls-files -- .claude CLAUDE.md .agents AGENTS.md .codex .mcp.json` returns something, the repo
commits its output, so commit regenerated files with the config change. If
`git check-ignore -v` shows them ignored, leave them out of every commit. If neither, ask once, and
on "default" write this block to the root `.gitignore`:

```gitignore
/.claude/
/CLAUDE.md
/.mcp.json
/.codex/
/AGENTS.md
/.agents/
```

The leading `/` matters: a bare `CLAUDE.md` matches at every depth and would swallow a hand-written
`CLAUDE.md` in a subdirectory the repo tracks on purpose.
