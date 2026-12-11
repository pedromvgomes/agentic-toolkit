---
name: bot-login-suffix-differs-by-api
kind: gotcha
description: GitHub names a bot account with a [bot] suffix over REST and without it over GraphQL, so a bot-login comparison must strip the suffix or read both sides from REST; a mixed comparison silently never matches.
anchors:
  - path: source/toolkit/internal/backlog/verify.go
    blob: 06a096c85e99
  - path: definitions/skills/pr-review-resolver/SKILL.md
    blob: 3ea3c9b1ac8a
confidence: verified
---

Two places compare a bot's login, and each takes a different way round the same split.

- `appliedByTrustedApp` (`source/toolkit/internal/backlog/verify.go:250-255`) strips the suffix:
  it matches `strings.TrimSuffix(actor.Login, "[bot]")` case-insensitively against
  `--trusted-app`, and only for `actor.Type == "Bot"`.
- `pr-review-resolver`'s `--checked-authors` rule reads every author from REST and never from
  GraphQL (`definitions/skills/pr-review-resolver/SKILL.md:139-141`), because the review App's
  login it derives carries the suffix (`:116`).

A new comparison has to pick one of the two. Comparing a GraphQL `author.login` with a login
read over REST fails closed and silently: nothing errors, the bot is simply never recognised.

A bot is also never looked up as a collaborator. `access.write` skips every actor whose type is
not `User` (`verify.go:272-275`), since the collaborator endpoint would read an App's slug as a
same-named user.
