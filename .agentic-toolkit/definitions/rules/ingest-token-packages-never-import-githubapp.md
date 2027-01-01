---
description: internal/usagetoken, internal/usageingest, internal/collector, internal/monitor and internal/sessioninit must never import internal/githubapp, and only usagetoken reads the ingest token.
---

# The ingest token packages must never import `internal/githubapp`

The ingest token goes to a host that is not GitHub's. A package that holds it and can also reach
the App's key could send that key, or an installation token minted from it, to the same host.
Keeping `internal/githubapp` out of reach makes that a matter of adding an import rather than
forgetting to remove one. The library's `github` package is kept out of reach the same way: it sends
whatever token it is given.

## Applies to

`source/toolkit/internal/usagetoken`, `source/toolkit/internal/usageingest`,
`source/toolkit/internal/collector`, `source/toolkit/internal/monitor` and
`source/toolkit/internal/sessioninit`, and any file added to any of them. Only `usagetoken` reads the token; only `usageingest` sends a credential off GitHub. The `collector` does neither:
it holds a `usageingest.Sender` and never sees the token. The `monitor` resolves the token through
`usagetoken` only, to refuse a `start` without one and to build the Sender in `run` and in `status`,
which asks the ingest service about it and prints its key id; it never
prints, logs or passes the token, and the collector it spawns resolves the token itself. `sessioninit` never
sees the token: it builds the body posted to the collector.

## Example

Bad: importing `internal/githubapp` into `usageingest` for a shared HTTP helper.
`TestTheIngestTokenPackagesCannotReachTheCredential`, `TestOnlyTheTokenPackageReadsTheIngestToken`
and `TestOnlyTheIngestSenderSendsACredentialOffGitHub` in
`source/toolkit/internal/cli/tests/credential_surface_test.go` fail if it happens.
