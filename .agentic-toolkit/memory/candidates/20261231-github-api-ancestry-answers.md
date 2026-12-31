---
about: "how GitHub's REST API answers ancestry questions differs from git: compare silently stops at 250 commits, overruns githubapp's 1 MiB read limit, and unknown shas are 404 or 422 by endpoint"
saw:
  - source/toolkit/internal/reviewloop/history.go
  - source/toolkit/internal/githubapp/client.go
---

Probed with read-only `gh api` calls against this repository on 2026-12-31:

- `compare/a...b` with no `per_page` returned 250 commits while `total_commits` was 300.
- `compare/...?per_page=1&page=1` was 1.3 MB (files and patches come on page 1); `githubapp.maxBody`
  is 1 MiB (`client.go:31`) and truncates through a `LimitReader`.
- `?per_page=1&page=2` was 15 KB, no files, and still carried `status` and `merge_base_commit`,
  for an identical range too.
- Unknown sha: `compare` 404, `commits/{sha}` 422, `git/commits/{sha}` 404.
- Short sha: `commits/{short}` 200, `git/commits/{short}` 404.
- `git/ref/heads/<prefix>` is 404, not a list. `git/ref/pull/N/head` answers.
- A merged pull request's head whose branch is deleted still resolves by sha and compares
  (`diverged`), though a fresh clone does not fetch it.
