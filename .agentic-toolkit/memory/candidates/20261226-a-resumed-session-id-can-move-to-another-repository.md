---
about: "claude --resume from another checkout runs SessionStart with the same session_id and that checkout as CLAUDE_PROJECT_DIR, so nothing keyed by session id may assume one repository"
saw:
  - source/toolkit/internal/sessioninit/sessioninit.go
  - source/toolkit/internal/usagestate/sessions.go
  - source/toolkit/internal/collector/sessions_moved_test.go
---

Measured on Claude Code 2.1.358 with a logging hook in headless runs:

- `claude -p --resume <id>` from repository B, for a session started in A: `source: resume`, the same
  `session_id`, `cwd` and `CLAUDE_PROJECT_DIR` both B.
- A `cd` to B inside the session, then `/compact`: `cwd` is B and `CLAUDE_PROJECT_DIR` stays A. That is why
  `Run` (`sessioninit.go`) prefers `CLAUDE_PROJECT_DIR`.

So a stored identity is kept only for the same directory, compared by `CwdDigest`
(`PutSessionCutShort`, `usagestate/sessions.go`); `sessions_moved_test.go` holds the case. Not measured: the
`/resume` picker, `--continue` and switching worktrees.
