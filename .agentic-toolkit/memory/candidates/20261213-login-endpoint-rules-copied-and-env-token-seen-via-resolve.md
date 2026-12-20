---
about: "usageingest.CheckEndpoint repeats usagetoken's validEndpoint rules and shares its IsLoopback predicate, but CheckEndpoint also refuses control, format and invalid UTF-8 characters, and the CLI learns that AGTK_USAGE_TOKEN is set only through usagetoken.Resolve's source because a guard test forbids reading the variable in cli"
saw:
  - source/toolkit/internal/usageingest/login.go
  - source/toolkit/internal/usagetoken
  - source/toolkit/internal/cli/usage_login.go
  - source/toolkit/internal/cli/tests/credential_surface_test.go
---

`usageingest.CheckEndpoint` repeats the rules of the unexported `validEndpoint` of the `usagetoken` package and calls its exported `usagetoken.IsLoopback` for the host test (the collector's Host guard calls the same predicate): https, or http only to a loopback host (localhost, 127.0.0.0/8 or ::1, never an IPv4-mapped address); a host; no userinfo, query or fragment, an empty `?` or `#` included; no trailing `/`. A change to the endpoint rules in one alone lets `usage login` accept an endpoint whose minted token then fails `usagetoken.Parse`, or refuse one the token format admits. `CheckEndpoint` additionally refuses an endpoint that is not valid UTF-8 or holds a control or format character (`printable` in `usageingest/login.go`), because it vouches for the endpoint being safe to print; `validEndpoint` has no such check. A token naming an endpoint with a literal U+202E therefore passes `Parse` and can be stored with `usage login --token-stdin`, while device login refuses that endpoint before it starts.

`warnIfEnvironmentWins` in `cli/usage_login.go` detects the environment variable by asking `usagetoken.Resolve()` for its source (`SourceEnv`), never by reading `AGTK_USAGE_TOKEN` itself: `TestOnlyTheTokenPackageReadsTheIngestToken` in `cli/tests/credential_surface_test.go` fails when any package but `usagetoken` reads the variable. `usage logout` removes the token file through the `usagetoken` package's file path.
