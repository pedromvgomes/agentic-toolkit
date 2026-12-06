---
about: "bump hashes only trees returned through linkGuard, and a file:// source counts as pinned only by a lock row at the same repository url"
saw:
  - source/toolkit/internal/bump/linkguard.go
  - source/toolkit/internal/bump/provider.go
  - source/toolkit/internal/bump/compare.go
---

`Provider.Provide` wraps every fetched tree in `guardLinks`, which Lstats each path component from the repository root and refuses a symlink anywhere on the way, so a candidate tag that commits a directory above a definition (such as `definitions/skills`) as a link out of the checkout cannot make `hashTree` read the operator's files; `lstatPath` in `compare.go` only sees the sub-FS below that point. A link that is the last component is still answered by `Lstat`/`ReadLink` so `hashLink` records it. `originOf` in `provider.go` returns the whole url for `file://`, not a shared `file://` origin, so a test fixture that needs a newly reached source on a pinned origin must put it in the pinned repository under another ref (`gitfixture` cannot commit symlinks, which is why the guard is tested over `os.DirFS`). `Compare` hashes the locked side over both the moved row and any lock row at the candidate ref, or content the other row provides reads as added and the Pin comes out proposed.
