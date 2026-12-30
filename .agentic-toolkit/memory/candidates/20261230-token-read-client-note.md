---
about: "ReadClient still wraps an unexported Client; new Read* methods live in files.go and thread_comments.go"
saw:
  - source/toolkit/internal/githubapp/client.go
  - source/toolkit/internal/githubapp/files.go
targets: token-read-client-cannot-post-by-type
verdict: still-true
---

`client.go:110-111` holds `c *Client` unembedded. `ReadFile` (`files.go:20`) and
`ReadThreadComments` (`thread_comments.go`) follow the Read* naming. The reflection test was not
re-read.
