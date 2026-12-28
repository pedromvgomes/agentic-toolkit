# The login keeps no pending state, and an ingest token lasts a year

`docs/adr/0042-the-ingest-token-is-minted-by-the-worker-and-carries-its-endpoint.md` has the Worker run a
GitHub device flow for `agtk usage login` and leaves open how it holds a login in progress and how long a
token lasts.

**The Worker passes GitHub's device flow through and stores nothing until it mints.** The `device_code` it
answers with is GitHub's own with the label of the machine appended, so a poll carries all the Worker
needs. The Worker exchanges the code with GitHub, reads the login, checks it against the allowlist and
discards GitHub's token. The flow needs a public client id and no client secret.

**The GitHub application behind the client id has no permissions.** The CLI holds GitHub's code, and with a
public client id it could exchange the code itself, against what ADR 0042 intends. The token it would get
reads only what is public.

**A token lasts one year.** Ingest reports it as `expiring` in the last 30 days, then refuses it. The token
can only write and can be revoked, so a shorter life would buy little and cost a gap in the data at every
missed renewal, because a lost export is not rebuilt.

**Removing a login from the allowlist stops its tokens.** Ingest checks the token's owner against the
allowlist on every request.

## Considered options

**A device flow of the Worker's own, with pending logins in the database.** Rejected. The unauthenticated
route would write to the database, expired logins would need clearing, and the Worker would need an
approval page. The page could show the machine's label, which makes the trick below harder and not
impossible.

**A token that never expires.** Rejected. A forgotten one would stay valid until somebody noticed it.

## Consequences

- A person can be tricked into approving a login somebody else started, as in any device flow. The other
  party gets a token that adds rows in that person's name and reads nothing. This is accepted: only an
  allowlisted login can be used, and the rows carry the key that wrote them.
- When GitHub has handed out its token and a later part of the login fails, the code is spent and the
  person starts the login again.
- When the answer that carries a new token is lost, its key stays stored and nobody holds its secret.
- The label is not trusted: whoever starts a login chooses it.
