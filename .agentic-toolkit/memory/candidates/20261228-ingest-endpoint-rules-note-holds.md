---
about: "the endpoint rules are still written in both CheckEndpoint and validEndpoint"
saw:
  - source/toolkit/internal/usageingest/login.go
  - source/toolkit/internal/usagetoken/token.go
targets: ingest-endpoint-rules-are-written-twice
verdict: still-true
---

Read `CheckEndpoint` (`usageingest/login.go`) and `validEndpoint` (`usagetoken/token.go:198`): same
rules, shared `IsLoopback` (`token.go:218`), and only `CheckEndpoint` applies `printable`. The
credential-surface test pointer was not re-checked.
