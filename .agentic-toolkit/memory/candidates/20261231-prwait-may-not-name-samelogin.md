---
about: "`prwait` may not name `githubapp.SameLogin`, so it compares bot logins itself"
saw:
  - source/toolkit/internal/cli/tests/credential_surface_test.go
---

`TestThePRWaitNamesNothingFromTheCredentialPackageButReadResults` in
`source/toolkit/internal/cli/tests/credential_surface_test.go` allow-lists the names `prwait` takes
from `githubapp`, and `SameLogin` is not among them.
