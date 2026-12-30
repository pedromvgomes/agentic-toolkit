---
name: credential-guards-are-hand-maintained-lists
kind: gotcha
description: Many credential-surface guards are scoped to package lists a person edits, so a new package is not covered until someone adds it by name.
anchors:
  - path: source/toolkit/internal/cli/tests/credential_surface_test.go
    blob: 0f77ce490baf
confidence: verified
---

`source/toolkit/internal/cli/tests/credential_surface_test.go` carries the guards that make ADR 0006's
"no credential reaches a model's process" a property rather than a sentence. These are list-scoped,
and the lists are plain Go literals someone maintains:

- `credentialSurface` (`:40`): `githubapp`, `reviewpost`, `reviewapprove`. Walked whole by
  `TestNoInstallationTokenIsWrittenAnywhere` (`:354`, bans `os.WriteFile`/`os.Create`/`os.OpenFile`
  outside `registrationWriter`, `:345`).
- `environmentSurface` (`:56`): `credentialSurface` plus `cli`, `relay`, `identity`, `selfupdate`,
  `config`, `cloudinit`, `usagetoken`, `usageingest`, `monitor`. Walked by
  `TestTheCredentialIsNeverPutIntoTheProcessEnvironment` (`:294`, bans `os.Setenv`/`os.Environ`).
- the slice in `TestTheModelInvokingPackagesCannotReachTheCredential` (`:102-106`): `reviewrun`,
  `curator`, `review`, checked with `go list -deps` against `credentialPackage` (`:35`).
- the slice in `TestNoReviewPathCanReachTheApproval` (`:529`), checked against `reviewapprove`.
- the slice in `TestTheIngestTokenPackagesCannotReachTheCredential` (`:775`), and the forbidden
  list in `TestTheSessionRegistrationClientCannotReachACredentialHolder` (`:795`).
- `backlogMayName` (`:153`) and `prWaitMayName` (`:196`): the only `githubapp` names those two
  packages may use. A new read type has to be added there.

Walking a package *whole* is deliberate, so files added to a listed package stay covered
(`:350-353`). A **new sibling package** is the hole: it is not walked, and nothing fails. The
exception is a package importing `go.vipengele.org/`, which
`TestEveryPackageImportingALibraryIsOnTheEnvironmentSurface` (`:662`) forces onto
`environmentSurface`.

Other guards walk all of `source/toolkit/internal/`, such as `TestOnlyOnePackageNamesTheApprovalEvent`
(`:491`), `TestNothingInTheBinaryWritesToARepository` (`:581`, bans the `writeEndpoints` fragments at
`:555`) and `TestOnlyTheTokenPackageReadsTheIngestToken` (`:823`). So: **when you add a package that
touches GitHub, a credential, or a model, add it to the lists in this file in the same commit.**

Related: [[review-is-model-free-reviewrun-is-not]].
