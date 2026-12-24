---
name: ingest-endpoint-rules-are-written-twice
kind: gotcha
description: usageingest.CheckEndpoint repeats usagetoken's unexported validEndpoint rules and adds a printable check, so changing one alone makes usage login and token parsing disagree about an endpoint.
anchors:
  - path: source/toolkit/internal/usageingest/login.go
    blob: 52f77836eb4c
  - path: source/toolkit/internal/usagetoken/token.go
    blob: 0bf5e697dc43
  - path: source/toolkit/internal/cli/usage_login.go
    blob: 62622f2126be
  - path: source/toolkit/internal/cli/tests/credential_surface_test.go
    blob: a75921d8a23f
confidence: verified
---

`CheckEndpoint` (`source/toolkit/internal/usageingest/login.go:501`) and `validEndpoint`
(`source/toolkit/internal/usagetoken/token.go:198`) each spell out the same rules: https, or http to
a loopback host; no userinfo, query, fragment or trailing `/`. They share only `IsLoopback`
(`token.go:218`). Changing one alone lets `usage login` start at an endpoint whose minted token then
fails to parse, or refuse one the token format admits.

They already differ on purpose: `CheckEndpoint` also refuses invalid UTF-8 and control or format
characters (`printable`, `login.go:621`), because it vouches that the endpoint is safe to print.
`validEndpoint` does not, so a parsed token's endpoint carries no such promise.

A related trap in the CLI: `warnIfEnvironmentWins` learns that `AGTK_USAGE_TOKEN` is set from
`usagetoken.Resolve()`'s source (`source/toolkit/internal/cli/usage_login.go:261-263`).
Reading the variable there directly fails `TestOnlyTheTokenPackageReadsTheIngestToken`
(`source/toolkit/internal/cli/tests/credential_surface_test.go:777`).
