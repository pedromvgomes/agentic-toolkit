---
name: token-read-client-cannot-post-by-type
kind: invariant
description: githubapp.ReadClient cannot post because it wraps rather than embeds *Client, but only a reflection test stops it gaining a non-Read method.
anchors:
  - path: source/toolkit/internal/githubapp/*.go
    matches:
      - path: source/toolkit/internal/githubapp/checks.go
        blob: 5211719cb6f0
      - path: source/toolkit/internal/githubapp/client.go
        blob: 9c8bf1af590d
      - path: source/toolkit/internal/githubapp/credential.go
        blob: 8a6deaaed1a3
      - path: source/toolkit/internal/githubapp/files.go
        blob: f3a956c45a97
      - path: source/toolkit/internal/githubapp/graphql.go
        blob: 5ab99057e716
      - path: source/toolkit/internal/githubapp/graphql_fallback.go
        blob: 8e0ba3f7ca0d
      - path: source/toolkit/internal/githubapp/issue_trust.go
        blob: 025b9cfbf390
      - path: source/toolkit/internal/githubapp/issues.go
        blob: 39d339a3bd07
      - path: source/toolkit/internal/githubapp/jwt.go
        blob: 901f79f5a323
      - path: source/toolkit/internal/githubapp/labels.go
        blob: 10e2be14f438
      - path: source/toolkit/internal/githubapp/parse.go
        blob: 626c1da5ff34
      - path: source/toolkit/internal/githubapp/pulls.go
        blob: 69fe20fdf606
      - path: source/toolkit/internal/githubapp/replies.go
        blob: c3dee4c92cf9
      - path: source/toolkit/internal/githubapp/thread_comments.go
        blob: a01ec508004e
      - path: source/toolkit/internal/githubapp/threads.go
        blob: 84a1dfe7b6b4
      - path: source/toolkit/internal/githubapp/viewer.go
        blob: ffa191e21b29
  - path: source/toolkit/internal/cli/tests/credential_surface_test.go
    blob: 0f77ce490baf
  - path: docs/adr/0019-a-token-reads-a-pull-request-and-never-posts.md
    blob: 29ba4fad82c5
confidence: verified
---

`ReadClient` (`source/toolkit/internal/githubapp/client.go:110-111`) holds an unexported `c *Client`
and does not embed it, so nothing `*Client` has is promoted. Its methods are spread over the
package (`client.go:126-168`, `checks.go:415-431`, `issues.go:366-403`, `issue_trust.go:362`,
`labels.go:63`, `viewer.go:36`, `files.go:20`, `thread_comments.go:151`) and every one is named `Read*`. `reviewapprove.GitHub` needs
`CreateReview`, and posting sites call `CreateReview` / `CreateFileComment` on `*githubapp.Client`,
so wiring a `ReadClient` into either is a compile error.

That holds only while no other method is added; the compiler does not forbid one.
`TestATokenClientReadsAndNothingElse` (`credential_surface_test.go:635`) reflects over the
exported methods, fails on any not prefixed `Read`, and asserts the type does not implement
`reviewapprove.GitHub`. Weakening it turns a compile-time impossibility into a convention.
