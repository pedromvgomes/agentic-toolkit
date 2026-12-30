---
name: backlog-import-guard-walks-subdirectories
kind: gotcha
description: The backlog import guard walks subdirectories, so a non-test helper program under internal/backlog that imports backlog itself fails it.
anchors:
  - path: source/toolkit/internal/cli/tests/credential_surface_test.go
    blob: 0f77ce490baf
confidence: verified
---

`assertNamesOnlyReadResults` uses `filepath.Walk` and checks every non-`_test.go` file under the
directory (`source/toolkit/internal/cli/tests/credential_surface_test.go:221-232`), for
`source/toolkit/internal/backlog` from
`TestTheBacklogNamesNothingFromTheCredentialPackageButReadResults` (`:179`). It flags module imports
outside the allowed credential package, so a harness placed in a subdirectory there that imports
`internal/backlog` fails. `_test.go` files are skipped. See
[[credential-guards-are-hand-maintained-lists]].
