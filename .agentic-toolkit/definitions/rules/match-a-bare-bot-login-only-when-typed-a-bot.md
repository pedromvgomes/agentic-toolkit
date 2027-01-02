---
description: A bare login stands for an App's `<slug>[bot]` only when GitHub types the account a bot.
---

# Match a bare login to an App only when GitHub types the account a bot

GraphQL names a bot by its bare `<slug>` and REST by `<slug>[bot]`, and a user can hold the slug as their login. Comparing logins alone lets that user's comment count as the App's.

## Applies to

Every comparison of a GitHub author or viewer login with an App's account under `source/toolkit/internal` and `source/agentic-toolkit`. Read the account type (`RootBot`, `LastBot`, `ThreadReply.Bot`, `CommentThread.Bot`, `SubmittedReview.Bot`, `Actor.Type`) beside the login; `github.SameLogin` alone does not tell the two apart. `ThreadComment` carries no type, only the REST login, so compare it with the full `<slug>[bot]`. The App's login a caller passes in, such as the one the ledger holds for `reviewanswers.ReadAnswer`, is compared the same way.

## Example

Good: `byLydite(login, app) || (bot && strings.EqualFold(login, app))` in `prwait`, or `reply.Bot && github.SameLogin(reply.Author, app)` in `reviewanswers`.

Bad: `strings.EqualFold(strings.TrimSuffix(login, "[bot]"), app)` with no type check.
