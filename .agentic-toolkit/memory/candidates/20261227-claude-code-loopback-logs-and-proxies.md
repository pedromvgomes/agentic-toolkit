---
about: "Claude Code's logs exporter and HTTP proxies: which versions send loopback logs through one"
saw:
  - source/toolkit/internal/monitor/telemetry.go
  - source/toolkit/internal/provider/monitor.go
  - docs/CONSUMER-GUIDE.md
---

With only `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` set to `http://127.0.0.1:<port>/v1/logs`, which is what
`agtk monitor init` writes, and `HTTPS_PROXY` and `HTTP_PROXY` set, whether Claude Code sends the logs
export through the proxy depends on its version and on `NO_PROXY`. Measured by running `claude -p`
against a recording listener and a recording proxy:

- `NO_PROXY=127.0.0.1`: 2.1.42, 2.1.100 and 2.1.109 to 2.1.112 were proxied; the versions tried from
  2.1.113 to 2.1.358 went direct.
- `NO_PROXY` unset: 2.1.190 was proxied; 2.1.191, 2.1.217 and 2.1.358 went direct.

So up to 2.1.190 the logs can go through a proxy, and `NO_PROXY` exempts them from 2.1.113 on only.
A sweep needs a run without `NO_PROXY`: a shell that sets it, as cloud sessions do, makes 2.1.113 to
2.1.190 look direct. It also needs a run without a proxy, because a session that ends at once exports
nothing.

A second leak lasts longer: up to 2.1.216, OTLP headers in managed settings go to the loopback
endpoint with the logs, proxy or not (docs/adr/0058). `MinClaudeVersion` in
source/toolkit/internal/provider/monitor.go is therefore 2.1.217, for the runs agtk registers and for
`agtk monitor init`. Init reads the version on every run, since managed settings can set a proxy it
does not see. It refuses an older one, and writes but says so when it cannot read the version.
