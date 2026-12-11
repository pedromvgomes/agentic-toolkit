---
name: usage-identity-is-stamped-once-per-session-by-the-parser
kind: gotcha
description: ParseSession stamps one Identity on every row of a session, taken from the parsing process's environment and the first non-empty cwd, so another account's transcript is labelled with the parser's account and a subagent's directory never changes its rows' repo.
anchors:
  - path: source/toolkit/internal/usage/session.go
    blob: 297c8b0fb263
  - path: source/toolkit/internal/usage/identity.go
    blob: ba30ed1599e5
confidence: verified
---

`ParseSession` resolves the identity once, after joining the main transcript and its subagent
files, and assigns the same value to every row
(`source/toolkit/internal/usage/session.go:52-55`). `ParseFile` never stamps. Two inputs feed it,
and neither comes from the row being stamped.

**The account comes from the parser's environment.** `ResolveIdentity` reads
`CLAUDE_CODE_ACCOUNT_UUID`, `CLAUDE_CODE_ORGANIZATION_UUID`, `CLAUDE_CODE_USER_EMAIL` and
`CLAUDE_CODE_REMOTE` through an injected lookup (`source/toolkit/internal/usage/identity.go:16-21`,
`:70-80`), and `ParseSession` passes `os.LookupEnv` (`session.go:52`). A transcript record
carries a `cwd` and no account, so running agtk under account A over account B's transcripts
labels every row A. The variable names were observed in a live cloud session's environment, not
taken from Claude Code documentation, so a rename upstream empties these fields with no error.

**The repo and project come from the first non-empty cwd in row order.** `sessionCwd`
(`session.go:60-67`) walks the rows as joined: main transcript first, then subagent files sorted
by name (`session.go:34-39`, `:69-72`). A subagent that ran in another directory keeps the main
transcript's repo, a session that changes directory partway keeps its first one, and a
subagent's cwd is used only when the main transcript yields none. An empty cwd makes `repoOf`
skip git instead of running it in the parser's own directory (`identity.go:85-91`).

See [[usage-parser-holds-only-the-last-message]] for which rows a parse yields at all.
