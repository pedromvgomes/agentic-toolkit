---
about: "review.DiffRange does not neutralise diff.relative or ignoreSubmodules, and folds renames; reviewgit's diff does"
saw:
  - source/toolkit/internal/review/git.go
  - source/toolkit/internal/reviewgit/reviewgit.go
---

`diffArgs` (`review/git.go:124`) passes `-M` and neither `--no-relative` nor
`--ignore-submodules=none`; `reviewgit.Repo.diff` (`reviewgit/reviewgit.go:252`) passes both and
`--no-renames`, so a path check built on the latter sees every old and new name. Read from the code,
not reproduced with a hostile git config.
