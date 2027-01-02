---
about: "reviewgit.Repo.Blob returns a symlink's target path as the file's content"
saw:
  - source/toolkit/internal/reviewgit/reviewgit.go
  - source/toolkit/internal/cli/prassess.go
---

`Repo.Blob` (`reviewgit/reviewgit.go:397`) runs `cat-file blob` on whatever `ls-tree` lists, so for a symlink
it returns the path the link points at. `assessmentPrompt` (`cli/prassess.go`) checks for mode `120000`
for that reason.
