---
about: "relay workflow could not be re-read"
saw:
  - source/toolkit/internal/relay/relay.go
targets: relay-workflow-builds-agtk-from-main
verdict: unchecked
---

gh api on pedromvgomes/agentic-toolkit-code-review-relay contents/.github/workflows/relay.yml answered 403 (repository not enabled for the session). relay.go:56-57 still lists only run and approve.
