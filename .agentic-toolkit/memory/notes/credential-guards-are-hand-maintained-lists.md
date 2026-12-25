---
name: credential-guards-are-hand-maintained-lists
kind: gotcha
description: Many credential-surface guards are scoped to package lists a person edits, so a new package is not covered until someone adds it by name.
anchors:
  - path: source/toolkit/internal/cli/tests/credential_surface_test.go
    blob: a75921d8a23f
confidence: verified
---

`source/toolkit/internal/cli/tests/credential_surface_test.go` carries the guards that make ADR 0006's
"no credential reaches a model's process" a property rather than a sentence. These are list-scoped,
and the lists are plain Go literals someone maintains:

- `credentialSurface` (`:39`): `githubapp`, `reviewpost`, `reviewapprove`. Walked whole by
  `TestNoInstallationTokenIsWrittenAnywhere` (`:350`, bans `os.WriteFile`/`os.Create`/`os.OpenFile`
  outside `registrationWriter`, `:341`).
- `environmentSurface` (`:55`): `credentialSurface` plus `cli`, `relay`, `identity`, `selfupdate`,
  `config`, `cloudinit`, `usagetoken`, `usageingest`, `monitor`. Walked by
  `TestTheCredentialIsNeverPutIntoTheProcessEnvironment` (`:290`, bans `os.Setenv`/`os.Environ`).
- the slice in `TestTheModelInvokingPackagesCannotReachTheCredential` (`:101-105`): `reviewrun`,
  `curator`, `review`, checked with `go list -deps` against `credentialPackage` (`:34`).
- the slice in `TestNoReviewPathCanReachTheApproval` (`:527-532`), checked against `reviewapprove`.
- the slice in `TestTheIngestTokenPackagesCannotReachTheCredential` (`:753`).
- `backlogMayName` (`:152`) and `prWaitMayName` (`:192`): the only `githubapp` names those two
  packages may use. A new read type has to be added there.

Walking a package *whole* is deliberate, so files added to a listed package stay covered
(`:346-349`). A **new sibling package** is the hole: it is not walked, and nothing fails. The
exception is a package importing `go.vipengele.org/`, which
`TestEveryPackageImportingALibraryIsOnTheEnvironmentSurface` (`:640`) forces onto
`environmentSurface`.

Other guards walk all of `source/toolkit/internal/`, such as `TestOnlyOnePackageNamesTheApprovalEvent`
(`:487`), `TestNothingInTheBinaryWritesToARepository` (`:572`, bans the `writeEndpoints` fragments at
`:551`) and `TestOnlyTheTokenPackageReadsTheIngestToken` (`:777`). So: **when you add a package that
touches GitHub, a credential, or a model, add it to the lists in this file in the same commit.**

Related: [[review-is-model-free-reviewrun-is-not]].
