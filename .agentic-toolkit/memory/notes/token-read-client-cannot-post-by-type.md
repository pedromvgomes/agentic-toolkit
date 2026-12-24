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
        blob: 130c48f3ed01
      - path: source/toolkit/internal/githubapp/credential.go
        blob: 8a6deaaed1a3
      - path: source/toolkit/internal/githubapp/graphql.go
        blob: 5ab99057e716
      - path: source/toolkit/internal/githubapp/graphql_fallback.go
        blob: 976282b0af42
      - path: source/toolkit/internal/githubapp/issue_trust.go
        blob: 025b9cfbf390
      - path: source/toolkit/internal/githubapp/issues.go
        blob: 6856783e8da7
      - path: source/toolkit/internal/githubapp/jwt.go
        blob: 901f79f5a323
      - path: source/toolkit/internal/githubapp/labels.go
        blob: 10e2be14f438
      - path: source/toolkit/internal/githubapp/parse.go
        blob: 626c1da5ff34
      - path: source/toolkit/internal/githubapp/pulls.go
        blob: 103dca9b1209
      - path: source/toolkit/internal/githubapp/replies.go
        blob: e52c2f3a769c
      - path: source/toolkit/internal/githubapp/threads.go
        blob: 753b7132f591
      - path: source/toolkit/internal/githubapp/viewer.go
        blob: ffa191e21b29
  - path: source/toolkit/internal/cli/tests/credential_surface_test.go
    blob: a75921d8a23f
  - path: docs/adr/0019-a-token-reads-a-pull-request-and-never-posts.md
    blob: 808576ffd485
confidence: verified
---

`ReadClient` (`source/toolkit/internal/githubapp/client.go:110-111`) holds an unexported `c *Client`
and does not embed it, so nothing `*Client` has is promoted. Its methods are spread over the
package (`client.go:126-157`, `checks.go:415-431`, `issues.go:265-297`, `issue_trust.go:362`,
`labels.go:63`, `viewer.go:36`) and every one is named `Read*`. `reviewapprove.GitHub` needs
`CreateReview`, and posting sites call `CreateReview` / `CreateFileComment` on `*githubapp.Client`,
so wiring a `ReadClient` into either is a compile error.

That holds only while no other method is added; the compiler does not forbid one.
`TestATokenClientReadsAndNothingElse` (`credential_surface_test.go:613`) reflects over the
exported methods, fails on any not prefixed `Read`, and asserts the type does not implement
`reviewapprove.GitHub`. Weakening it turns a compile-time impossibility into a convention.
