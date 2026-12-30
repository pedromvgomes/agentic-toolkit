---
about: "a release of a second toleo module becomes this repository's GitHub Latest release, which install.sh and agtk update read as the newest agtk"
saw:
  - .toleo.yaml
  - install.sh
  - source/toolkit/internal/selfupdate/selfupdate.go
---

toleo (source read at pseudo-version 9c0924adcb72, changelog top v0.7.0) sets `Latest` per module:
stable and no higher tag of that module (`internal/publish/publish.go`, `Release.Latest`), sent as
`make_latest` when the draft is finalized (`internal/github/rest.go`, `FinalizeRelease`). No key of
`.toleo.yaml` turns it off (`internal/config/parse.go`, the `p.mapping` key lists).

`go.vipengele.org/update@v0.2.4` `github.go`: the Stable channel follows `/releases/latest`
(`latestByRedirect`); a tag that is not `vX.Y.Z` is a `TagError` with no fallback to the release
list. Binaries already installed cannot be fixed by a change here.

`install.sh:172-178` takes the last path segment of the redirect. Whether GitHub leaves the slashes
of a tag unescaped there is unchecked: unescaped yields the other module's bare version under
agtk's tags, escaped fails the tag character check.
