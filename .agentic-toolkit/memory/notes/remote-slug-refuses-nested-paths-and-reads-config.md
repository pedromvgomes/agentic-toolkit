---
name: remote-slug-refuses-nested-paths-and-reads-config
kind: gotcha
description: gitremote.RemoteSlug reads remote.<n>.url via git config (not get-url) and refuses any path that is not exactly owner/repo, so it rejects the cloud local-proxy remote.
anchors:
  - path: source/toolkit/internal/gitremote/gitremote.go
    blob: c2f03b18a117
  - path: source/toolkit/internal/gitremote/tests/gitremote_test.go
    blob: 6de45275c506
  - path: source/toolkit/internal/usageidentity/identity.go
    blob: 5eafad65089b
  - path: source/toolkit/internal/usageidentity/tests/identity_test.go
    blob: 3b110b759dda
confidence: verified
---

`RemoteSlug(dir, remote)` and `RemoteSlugContext` (`gitremote/gitremote.go`) run
`git config --get remote.<n>.url`, deliberately not `git remote get-url`, which applies
`url.<base>.insteadOf` and can turn a GitHub address into a local mirror path.

`slugRE` is end-anchored with no host check; a path with more than two segments is refused, not
truncated (tests: `gitremote/tests/gitremote_test.go:14,48`). Claude Code's cloud proxy form
`http://local_proxy@127.0.0.1:PORT/git/owner/repo` has three segments, so it is refused.

`usageidentity.ResolveIdentity` shows the consequence: with a refused remote the Repo is nil and the
Project falls back to the checkout's directory name (`usageidentity/identity.go:36-45`), tested with
the proxy URL at `usageidentity/tests/identity_test.go:119`. Any other owner/repo derivation that must
work in cloud sessions needs its own handling of that form.
