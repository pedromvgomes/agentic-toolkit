---
about: "ReadClient has far more than three methods (issues, permission, trust, viewer and others), all named Read*; the reflection test is still the only guard"
saw:
  - source/toolkit/internal/githubapp/client.go
  - source/toolkit/internal/githubapp/issues.go
  - source/toolkit/internal/githubapp/issue_trust.go
  - source/toolkit/internal/githubapp/viewer.go
  - source/toolkit/internal/cli/tests/credential_surface_test.go
targets: token-read-client-cannot-post-by-type
verdict: still-true
---

The wrap-not-embed invariant holds (`client.go`, `type ReadClient struct { c *Client }`) and
`TestATokenClientReadsAndNothingElse` still fails on a non-`Read` method. The note's sentence
listing only ReadPullRequest, ReadReviewThreads, ReadSubmittedReviews as its methods is false.
