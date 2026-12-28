---
about: "Claude Code's logs exporter and HTTP proxies: which versions send loopback logs through one"
saw:
  - source/toolkit/internal/monitor/telemetry.go
  - docs/CONSUMER-GUIDE.md
---

With only `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` set to `http://127.0.0.1:<port>/v1/logs`, which is what
`agtk monitor init` writes, and `HTTPS_PROXY` and `HTTP_PROXY` set, Claude Code 2.1.112 and older
send the logs export through the proxy, even with `NO_PROXY=127.0.0.1`. 2.1.113 and newer connect to
the loopback endpoint directly.

Measured by running `claude -p` against a recording listener and a recording proxy: 2.1.42, 2.1.100
and 2.1.109 to 2.1.112 were proxied; 2.1.113, 2.1.114, 2.1.117, 2.1.124, 2.1.136, 2.1.143, 2.1.150,
2.1.200, 2.1.258, 2.1.300 and 2.1.358 went direct. A run without a proxy is needed as a control,
because a session that ends at once exports nothing.

`agtk monitor init` documents 2.1.113 as the minimum and states it in its output on every run. With
a proxy variable set it refuses an older version that `claude --version` reports. It reads the version
only then, from the `claude` on `PATH`, proceeds when it cannot read it, and does not cover another
version run later. Refusing on any proxy variable alone would stop it in cloud sessions, which set
one, on versions that are not affected.
