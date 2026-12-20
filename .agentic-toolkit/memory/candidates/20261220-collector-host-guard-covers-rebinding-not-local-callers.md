---
about: "The Collector's listener is unauthenticated for local callers by decision, but refuses a non-loopback Host so a DNS-rebinding web page cannot reach it"
saw:
  - source/toolkit/internal/collector/server.go
  - source/toolkit/internal/usagetoken/token.go
---

`loopbackHostOnly` in `source/toolkit/internal/collector/server.go` wraps the mux and answers 403 to any request whose `Host` is not localhost, 127.0.0.0/8 or ::1, using `usagetoken.IsLoopback` (`source/toolkit/internal/usagetoken/token.go`), the one loopback rule the token format and the Sender share. A page whose hostname is rebound to 127.0.0.1 is same-origin and sends `application/json` without a CORS preflight, so the Content-Type check alone does not stop it; its Host is the attacker's name. The listener has no shared secret and no Unix socket: it is unauthenticated to every local process and user, the threat model ADR 0058 accepts (owner-only token file, shared hosts out of scope).
