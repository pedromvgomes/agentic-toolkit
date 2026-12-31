---
about: "the credential guards look only under source/toolkit (most only under internal/), so GitHub client code moved to a public module silently leaves their scope"
saw:
  - source/toolkit/internal/cli/tests/credential_surface_test.go
  - .github/workflows/ci-test.yml
---

In `credential_surface_test.go`: `TestNothingInTheBinaryWritesToARepository` (`:585`) and
`TestOnlyTheIngestSenderSendsACredentialOffGitHub` (Authorization headers, `WithBaseURL`) walk
`source/toolkit/internal`; `TestOnlyOnePackageNamesTheApprovalEvent` (`:494`) does too.
`credentialSurface`/`environmentSurface` (`:40-66`) are directory lists under it.
CI runs `go -C source/toolkit test`
(`ci-test.yml`), so a second module's tests are not run either.

Also: a shared transport cannot sit in the new module's `internal/` for `agtk` to use. Go's internal
rule goes by import-path prefix, and the toolkit's declared path is the repo root (`go.mod`).
