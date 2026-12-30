---
name: bump-source-trees-are-link-guarded-and-file-origins-are-exact
kind: gotcha
description: bump hashes only trees returned through guardLinks, and a file:// source counts as pinned only by a lock row at the same repository url.
anchors:
  - path: source/toolkit/internal/bump/linkguard.go
    blob: 1bb82279b22e
  - path: source/toolkit/internal/bump/provider.go
    blob: 66cf9b944e48
  - path: source/toolkit/internal/bump/compare.go
    blob: e41d537dcf3e
confidence: suspect
---

`Provider.Provide` (`bump/provider.go:223`, call at `:228`) wraps every fetched tree in `guardLinks` (`bump/linkguard.go:20`), which Lstats each path component
from the repository root and refuses a symlink anywhere on the way, so a candidate tag that commits a directory above a
definition (such as `definitions/skills`) as a link out of the checkout cannot make `hashTree` read the operator's
files; `lstatPath` in `compare.go` only sees the sub-FS below that point. A link that is the last component is still
answered by `Lstat`/`ReadLink` so `hashLink` records it. `originOf` (`provider.go:288`) returns the whole url for
`file://`, not a shared `file://` origin, so a test fixture that needs a newly reached source on a pinned origin must
put it in the pinned repository under another ref (`gitfixture` cannot commit symlinks, which is why the guard is
tested over `os.DirFS`). `Compare` hashes the locked side over both the moved row and any lock row at the candidate
ref, or content the other row provides reads as added and the Pin comes out proposed. The guard and
`originOf` were read when curating; the `gitfixture` and `Compare` claims were not. See [[anchored-symlinks-are-refused-not-followed]].
