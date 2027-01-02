---
about: "posting still needs the App registration or a relay"
saw:
  - source/toolkit/internal/cli/codereview_pr.go
  - source/toolkit/internal/githubapp/client.go
  - source/toolkit/internal/relay/relay.go
targets: code-review-app-credential-is-machine-local
verdict: still-true
---

relayVariable is at codereview_pr.go:324, routeToRelay :552, resolvePullRequest :380, readUnanchored :456. ReadClient built in readPullRequestWithToken (codereview_pr.go:505). Line pointers into credential.go were not all re-checked.
