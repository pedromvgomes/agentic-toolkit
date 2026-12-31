---
about: "several backlog trust checks have no Go test of their own; only the agtk-rules shared cases reach them"
saw:
  - source/toolkit/internal/backlog/verify.go
  - source/toolkit/internal/githubapp/issue_trust.go
  - source/toolkit/internal/githubapp/issues.go
  - contracts/agtk-rules/v1/backlog/*.json
---

Found by reading the 162 cases against the tests in `internal/backlog/tests`,
`internal/githubapp/tests` and `internal/cli/tests`. No coverage or mutation run was made.

No Go test outside `internal/rulescontract` reaches these:

- `ReadIssueTrust` refusing an answer about another issue (`issue_trust.go`, `out.Number != number`).
- A GraphQL label event naming no label (`issue_trust.go`, `node.Label == nil`); the REST one is tested.
- A next page with an empty cursor (both loops in `ReadIssueTrust`).
- `sameIssueState` on a later label-event page, and a later GraphQL page that fails.
- A REST label event with no id or a zero time (`issues.go`, `ReadLabelEvents`).
- A login with `/` or `?` being path-escaped in `ReadPermission`.
- `CanWrite` refusing `write` with role `none`.
- The order of refusals in `Verify` beyond record-before-permission.

If `contracts/agtk-rules` and `rulescontract` are gone, these need tests in the packages above.
