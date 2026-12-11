---
description: internal/usagetoken and internal/usageingest must never import internal/githubapp, and only usagetoken reads the ingest token.
---

# The ingest token packages must never import `internal/githubapp`

The ingest token goes to a host that is not GitHub's. A package that holds it and can also reach
the App's key could send that key, or an installation token minted from it, to the same host.
Keeping `internal/githubapp` out of reach makes that a matter of adding an import rather than
forgetting to remove one.

## Applies to

`source/toolkit/internal/usagetoken` and `source/toolkit/internal/usageingest`, and any file added
to either. Only `usagetoken` reads the token; only `usageingest` sends a credential off GitHub.

## Example

Bad: importing `internal/githubapp` into `usageingest` for a shared HTTP helper.
`TestTheIngestTokenPackagesCannotReachTheCredential`, `TestOnlyTheTokenPackageReadsTheIngestToken`
and `TestOnlyTheIngestSenderSendsACredentialOffGitHub` in
`source/toolkit/internal/cli/tests/credential_surface_test.go` fail if it happens.
