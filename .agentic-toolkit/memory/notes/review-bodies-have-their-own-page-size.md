---
name: review-bodies-have-their-own-page-size
kind: gotcha
description: A query returning review bodies pages at reviewsPerPage (10), not the general pageSize (25), because a review body is the largest document on a pull request.
anchors:
  - path: source/toolkit/internal/githubapp/replies.go
    blob: e52c2f3a769c
  - path: source/toolkit/internal/githubapp/graphql.go
    blob: 5ab99057e716
  - path: source/toolkit/internal/githubapp/client.go
    blob: 130c48f3ed01
confidence: verified
---

`source/toolkit/internal/githubapp` has two page-size constants and they are not interchangeable.
`pageSize = 25` (`source/toolkit/internal/githubapp/graphql.go:99`) is the general one.
`reviewsPerPage = 10` (`source/toolkit/internal/githubapp/replies.go:274`) exists because a review body
states everything the review found that no comment carries, so it is the largest single document on a
pull request.

The bound that makes this matter is `maxBody = 1 << 20` (`source/toolkit/internal/githubapp/client.go:31`),
applied by `io.LimitReader` to every response (`client.go:220`). GitHub accepts large review bodies and
they come from anyone who can review the pull request, so a page of 25 full bodies can overrun the
limit and arrive as a JSON parse failure rather than as data. In the review path that surfaces as
`priorThreads` reporting the threads unreadable, and the run reposting findings somebody has already
answered.

`ReadSubmittedReviews` (`source/toolkit/internal/githubapp/replies.go:303`) reads review bodies for both
approval and the pre-panel "has this head been reviewed" check (see
[[suppression-requires-a-complete-verdict]]). It has a GraphQL form and a REST one (`:392`), and both
page at `reviewsPerPage`.
