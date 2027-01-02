---
about: "ReadIssueComments keeps only the author login, so a marker in an issue comment can be trusted by exact <slug>[bot] login alone: no author type, app id or editor is read"
saw:
  - source/agentic-toolkit/github/checks.go
  - source/agentic-toolkit/prwait/lydite.go
---

IssueComment (checks.go:77-85) has ID, Author, Body, CreatedAt, UpdatedAt; ReadIssueComments (checks.go:363) decodes user.login only, not user.type, performed_via_github_app or an editor. The existing trusted-comment reader, lydite detail, compares the full <app>[bot] login (prwait/lydite.go:56,63). githubapp has no issue-comment write (githubapp/pulls.go: CreateReview, CreateFileComment only).
