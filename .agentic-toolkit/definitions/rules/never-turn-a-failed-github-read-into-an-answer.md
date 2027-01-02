---
description: A GitHub read that fails is an error, never "no", "none" or a reason to fall back to an older answer
---

# Return a failed GitHub read as an error, never as an answer

The review loop acts on what these reads say, and the Factory's server merges on it (ADR 0079). A failed read taken for "no such commit" loses or rejects a phase, and a permission that cannot be read, passed over, applies an older answer the owner has replaced.

## Applies to

`source/agentic-toolkit/githubhistory`, `reviewanswers` and `prwait`, every `reviewloop.History`, and their callers. Only GitHub saying a thing does not exist is an answer. It says the same of a repository the token cannot read, so `githubhistory` also reads the branch's head.

## Example

Good: `ReadAnswer` returns no answer, with `Unreadable` set, at a reply whose author's permission cannot be read.

Bad: `if err != nil { continue }` on that read, or `return "", nil` from `ResolveCommit` on a timeout.
