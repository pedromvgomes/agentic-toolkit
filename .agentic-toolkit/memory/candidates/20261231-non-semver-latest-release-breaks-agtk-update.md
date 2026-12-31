---
about: "a prefixed module tag holding GitHub Latest makes `agtk update` fail with TagError, and `git describe` in the Makefile would stamp dev builds from that tag"
saw:
  - .toleo.yaml
  - install.sh
  - Makefile
targets: a-second-toleo-module-can-take-github-latest
verdict: still-true
---

`go.vipengele.org/update@v0.2.4` `github.go:530-540` returns the whole decoded path after `/tag/`, so the
tag is `source/x/v1.2.3`; `checkStableTag` (`:545`) rejects it and `latestByRedirect` returns the error
with no API fallback. toleo `internal/publish/publish.go:286` marks each module's highest stable
release Latest; `internal/config/parse.go:409` has no key for it.
`install.sh` takes `${location##*/}`: with unescaped slashes it would pick the bare version, which for
0.x collides with existing agtk tags (not checked how GitHub escapes).
`Makefile:4` runs `git describe --tags` with no `--match`.
