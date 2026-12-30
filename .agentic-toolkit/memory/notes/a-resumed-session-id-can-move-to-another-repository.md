---
name: a-resumed-session-id-can-move-to-another-repository
kind: gotcha
description: claude --resume from another checkout runs SessionStart with the same session_id and that checkout as CLAUDE_PROJECT_DIR, so nothing keyed by session id may assume one repository.
anchors:
  - path: source/toolkit/internal/sessioninit/sessioninit.go
    blob: 8010bf649183
  - path: source/toolkit/internal/usagestate/sessions.go
    blob: 3e7893ab3e63
confidence: suspect
---

Reported from a measurement on Claude Code 2.1.358 with a logging hook in headless runs, not
re-run by the curator:

- `claude -p --resume <id>` from repository B, for a session started in A: `source: resume`, the same
  `session_id`, and `cwd` and `CLAUDE_PROJECT_DIR` both B.
- A `cd` to B inside the session, then `/compact`: `cwd` is B and `CLAUDE_PROJECT_DIR` stays A.

In the code, `Run` prefers `CLAUDE_PROJECT_DIR`
(`source/toolkit/internal/sessioninit/sessioninit.go:109`), and a stored identity is kept only for the
same directory, compared by `CwdDigest` (`PutSessionCutShort`,
`source/toolkit/internal/usagestate/sessions.go:74-76`). Not measured: the `/resume` picker,
`--continue` and switching worktrees.
