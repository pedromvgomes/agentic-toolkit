---
about: "reading an opt-in policy file from a base branch over the API: a 404 does not tell a missing file from a missing branch"
saw:
  - source/agentic-toolkit/github/files.go
  - source/agentic-toolkit/github/commits.go
  - source/toolkit/internal/cli/codereview_pr.go
---

`ReadClient.ReadFile(ctx, ref, path)` (`github/files.go:20`) returns `ErrNotFound` for a missing
branch as for a missing file, so a caller that treats 404 as "the repo has not opted in" must first
resolve the branch tip with `ReadClient.ReadRef("refs/heads/<base>")` (`github/commits.go:27`) and
read the file at that commit. `PullRequest.BaseSHA` is not used anywhere as the branch tip: the
checkout path gets the tip with ls-remote (`baseTip`, `codereview_pr.go:831`).
