# A token reader falls back to `gh`'s stored login

Widens the token clauses of `0019-a-token-reads-a-pull-request-and-never-posts.md`,
`0020-a-relay-posts-as-the-app-from-a-separate-repository.md`,
`0028-a-backlog-item-is-trusted-by-who-wrote-it.md`,
`0029-a-pull-request-is-waited-on-by-agtk-not-by-the-session.md` and
`0034-a-retired-label-is-deleted-only-by-a-person.md`. Each of them reads "the first of `GH_TOKEN` and
`GITHUB_TOKEN` that holds a value". The planning skills create issues and labels through `gh`, which
works on its stored login. So once `agtk backlog labels sync` owned the labels, a planning run on a
repository that lacked them failed where a machine exported no token, even though `gh` was logged
in and could have written them.

## Decision

**Every command that reads with the caller's token takes it from `GH_TOKEN`, then `GITHUB_TOKEN`,
then `gh auth token --hostname github.com`.** The `gh` call runs only when neither variable holds a
value. It takes `gh`'s active login for `github.com`, whatever `GH_HOST` or `gh`'s default host
says, and passes no `--user`. A command that takes the token from `gh` says so once on stderr, so a
shell that failed to export the intended user's token shows it at once rather than acting
silently as whichever account `gh` has active. The token stays in the process's memory and is
never put into an environment. Where `gh` is missing, logged out or fails, the
command fails as before, and its error names both variables and `gh auth login`. The fallback lives
in the one place every such command gets its token, so `backlog list|verify|labels sync`, `pr wait`,
the token-backed read paths of `code-review` and the relay's dispatch all resolve the same way.

The App registration's precedence does not change. ADR 0019's read paths still read as the App when
the machine is registered, and ADR 0028/0029's commands still never do. `gh`'s login is a person's
token like the variables, so "only with a token" still holds.

## Considered options

**Fall back for `labels sync` only.** This keeps the change small. Rejected: two commands in one
session would then resolve different identities from the same machine, and a skill that runs both
could read as one user and write as another.

**Have each skill pass `GH_TOKEN=$(gh auth token)`.** Rejected: the compound command no longer
matches a pre-approval such as `Bash(agtk backlog labels sync*)`, so an unattended run stops on a
permission prompt.

**Keep variables only, and have the skill tell the user to export one.** Rejected: planning would
fail on a repository and machine where it works today.

## Consequences

- A machine with a logged-in `gh` needs no exported token for any `agtk` read or label sync.
- A cloud session with neither the variables nor `gh` still fails. `pr wait` still exits 6 there,
  and the skill polls for itself.
- Where `gh` holds several accounts, the active one is used. A `gt` bare repository's `.envrc`
  exports `GH_TOKEN` for its user, so the fallback runs there only in a shell that did not load
  it, which is the case the stderr line exists for: a label sync would otherwise write label
  events under an account nobody chose.
- A `gh` login is usually an OAuth token broader than an exported fine-grained one. The relay's
  boundary (ADR 0020) rests on what `internal/relay` requests, not on the token's scope, so it
  holds either way.
