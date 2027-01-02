---
about: "run-name discovery still has two paths"
saw:
  - source/toolkit/internal/relay/relay.go
  - source/toolkit/internal/relay/await.go
targets: relay-run-discovery-has-two-paths
verdict: still-true
---

Dispatch sends return_run_details (relay.go:186); runName is at await.go:24, DisplayTitle at await.go:34. The relay repo's run-name was not checked (no access).
