---
about: "usageingest.CheckEndpoint copies usagetoken's unexported endpoint rules, and the CLI learns that AGTK_USAGE_TOKEN is set only through usagetoken.Resolve's source because a guard test forbids reading the variable in cli"
saw:
  - source/toolkit/internal/usageingest/login.go
  - source/toolkit/internal/usagetoken
  - source/toolkit/internal/cli/usage_login.go
  - source/toolkit/internal/cli/tests/credential_surface_test.go
---

`CheckEndpoint` and `loopbackHost` in `usageingest/login.go` repeat, rule for rule, the unexported endpoint validation and loopback test of the `usagetoken` package, because the token format's rules were not exported. A change to the endpoint rules in `usagetoken` alone leaves `usage login` accepting endpoints whose minted tokens then fail `usagetoken.Parse`; the two must be edited together until `usagetoken` exports one validator.

`warnIfEnvironmentWins` in `cli/usage_login.go` detects the environment variable by asking `usagetoken.Resolve()` for its source (`SourceEnv`), never by reading `AGTK_USAGE_TOKEN` itself: `TestOnlyTheTokenPackageReadsTheIngestToken` in `cli/tests/credential_surface_test.go` fails when any package but `usagetoken` reads the variable. `usagetoken` also has no removal function, so `usage logout` deletes the file with `os.Remove` on `usagetoken.File()`.
