---
about: "bot logins still differ by [bot] suffix between REST and GraphQL; the resolver rule now lives in a catalog reference file"
saw:
  - source/toolkit/internal/backlog/verify.go
  - .agentic-toolkit/catalog/skills/pr-review-resolver/references/checked-authors.md
targets: bot-login-suffix-differs-by-api
verdict: still-true
---

`appliedByTrustedApp` in `backlog/verify.go` strips `[bot]` and requires `actor.Type == "Bot"`;
`access.write` skips every non-`User` actor. The note's `definitions/skills/pr-review-resolver/SKILL.md`
anchor is gone: the resolver text is under `.agentic-toolkit/catalog/skills/pr-review-resolver/`.
