---
about: "GitHub refuses a relay dispatch whose inputs pass 65,535 characters with 422 `inputs are too large`; the owner questions are split to fit it and a relayed review is not"
saw:
  - source/toolkit/internal/relay/relay.go
  - source/toolkit/internal/cli/codereview_ask.go
  - source/toolkit/internal/cli/codereview_pr.go
---

`Request.Fits` (`relay.go`) measures the inputs as they are sent, JSON escapes included. Only `asker.batch`
(`codereview_ask.go`) calls it. The review path (`codereview_pr.go`, where it builds `relay.Request` with
`Payload: string(raw)`) puts the body and every inline and file comment in one dispatch without checking, so a review
with enough findings is refused, and running it again sends the same size. One question about a bug with a chain of
23 findings took about 19,000 characters, so three fit in a dispatch.
