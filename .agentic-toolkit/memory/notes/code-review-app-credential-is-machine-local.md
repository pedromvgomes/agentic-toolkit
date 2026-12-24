---
name: code-review-app-credential-is-machine-local
kind: gotcha
description: Posting or approving a review needs the GitHub App registration on this machine or a configured relay's, never a bare GH_TOKEN; a token only reads, so an ephemeral container must register per run or use the relay.
anchors:
  - path: source/toolkit/internal/githubapp/credential.go
    blob: 8a6deaaed1a3
  - path: source/toolkit/internal/cli/codereview_initialize.go
    blob: 324e51120083
  - path: source/toolkit/internal/cli/codereview_pr.go
    blob: 724183b20e4b
  - path: source/toolkit/internal/githubapp/client.go
    blob: 130c48f3ed01
  - path: source/toolkit/internal/relay/relay.go
    blob: adceaece2320
confidence: suspect
---

The App credential is two files under agtk's config dir (`github-app.id`, `github-app.pem`,
`source/toolkit/internal/githubapp/credential.go:31-34`); `Load` refuses a key file or directory
other accounts can reach (`:200-205`). No file in `internal/githubapp` calls `os.Getenv`.
A token is looked for in `internal/cli`: `GH_TOKEN`, then `GITHUB_TOKEN` (`tokenVariables`,
`codereview_pr.go:168`), then `gh auth token` (`ghAuthToken`, `:254`). It feeds a read-only client
when no registration exists (`githubapp.NewReadClient`, `:467`, see
[[token-read-client-cannot-post-by-type]]) and dispatches a configured relay. A bare token is never
the identity that posts.

Posting `run --pr` and `approve` resolve through the registered client; unregistered, they
refuse unless `AGTK_CODE_REVIEW_RELAY` (`relayVariable`, `codereview_pr.go:280`) names a relay,
which dispatches a workflow in a separate repository that posts as the App (ADR 0020). Reads fall
back to a token only when the error is `Unregistered` (`codereview_pr.go:428`); a partial
registration still refuses. `--json` refuses to relay (`:533`). The non-interactive registration
path is `register --key-stdin` (`codereview_initialize.go:51`), but it still writes both files, so
every fresh container must run it.

Why an App at all is in ADRs 0006, 0009, 0012, 0019 and 0020. Suspect: the ADR-derived reasoning
and the relay repository's own workflow were not re-checked here; the pointers above were.
