---
about: "the backlog import guard walks subdirectories, so a helper program cannot live under internal/backlog"
saw:
  - source/toolkit/internal/cli/tests/credential_surface_test.go
---

assertNamesOnlyReadResults uses filepath.Walk over `source/toolkit/internal/backlog` and checks every
non-_test.go file: any module import other than internal/githubapp is an offender. A non-test harness
under that tree that imports internal/backlog itself would fail
TestTheBacklogNamesNothingFromTheCredentialPackageButReadResults. _test.go files are skipped.
