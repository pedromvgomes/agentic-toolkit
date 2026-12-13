---
about: "usageingest.CheckEndpoint and loopbackHost apply the same endpoint rules as usagetoken's unexported validEndpoint and isLoopback, and the CLI learns that AGTK_USAGE_TOKEN is set only through usagetoken.Resolve's source because a guard test forbids reading the variable in cli"
saw:
  - source/toolkit/internal/usageingest/login.go
  - source/toolkit/internal/usagetoken
  - source/toolkit/internal/cli/usage_login.go
  - source/toolkit/internal/cli/tests/credential_surface_test.go
---

`usageingest.CheckEndpoint` and `loopbackHost` apply the same endpoint rules as the unexported `validEndpoint` and `isLoopback` of the `usagetoken` package. The two must accept the same endpoints: a change to one alone lets `usage login` accept an endpoint whose minted token then fails `usagetoken.Parse`, or refuse one the token format admits.

`warnIfEnvironmentWins` in `cli/usage_login.go` detects the environment variable by asking `usagetoken.Resolve()` for its source (`SourceEnv`), never by reading `AGTK_USAGE_TOKEN` itself: `TestOnlyTheTokenPackageReadsTheIngestToken` in `cli/tests/credential_surface_test.go` fails when any package but `usagetoken` reads the variable. `usage logout` removes the token file through the `usagetoken` package's file path.
