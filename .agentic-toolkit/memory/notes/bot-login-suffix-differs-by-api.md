---
name: bot-login-suffix-differs-by-api
kind: gotcha
description: GitHub names a bot account with a [bot] suffix over REST and without it over GraphQL, so a bot-login comparison must strip the suffix or read both sides from REST; a mixed comparison silently never matches.
anchors:
  - path: source/toolkit/internal/backlog/verify.go
    blob: 810a75f23c6c
  - path: .agentic-toolkit/catalog/skills/pr-review-resolver/references/checked-authors.md
    blob: 90bb24645cd7
confidence: verified
---

Two places compare a bot's login, and each takes a different way round the same split.

- `appliedByTrustedApp` (`source/toolkit/internal/backlog/verify.go:306-311`) strips the suffix:
  it matches `strings.TrimSuffix(actor.Login, "[bot]")` case-insensitively against
  `--trusted-app`, and only for `actor.Type == "Bot"`.
- `pr-review-resolver`'s `--checked-authors` rule reads every author from REST and never from
  GraphQL
  (`.agentic-toolkit/catalog/skills/pr-review-resolver/references/checked-authors.md:64-66`),
  because the review App's login it derives carries the suffix (`:39`).

A new comparison has to pick one of the two. Comparing a GraphQL `author.login` with a login
read over REST fails closed and silently: nothing errors, the bot is simply never recognised.
One place that looks to do this is [[pr-wait-lydite-thread-exclusion-may-not-match-over-graphql]].

A bot is also never looked up as a collaborator. `access.write` skips every actor whose type is
not `User` (`verify.go:329-331`), since the collaborator endpoint would read an App's slug as a
same-named user.
