# A pull request's facts set floors under its risk, and merge stops at a repo's maximum

Supersedes `docs/adr/0053-a-merge-verdict-is-hard-stops-then-a-graded-risk-level.md`. Amends
`docs/adr/0054-merge-policy-is-read-from-the-base-ref-and-a-repo-opts-in.md` for where the merge
settings live, and `docs/adr/0019-a-token-reads-a-pull-request-and-never-posts.md` for the one
write a token makes beside labels.

The **Factory** is an external system that calls `agtk`. It does not carry the rules for when a
pull request may be merged: a repository states its limit, and `agtk` applies it.

## Decision

**`agtk pr assess` rates a pull request `low`, `medium` or `high`, and `agtk pr merge` merges it
only when the rating is within the repository's maximum.**

**A fact that bears on a merge sets a floor under the rating, not a separate hard stop.** Each
rule forces a lowest level on its own, so no fact is weighed away by another. The model may raise
the level and never lowers it.

**Each of these forces `high`:** an unresolved comment thread, no approval of the head by the
review App the repository names, and a change to a dangerous path. CI workflows and actions,
`.lydite/`, the entry manifest and the assessment prompt are dangerous in every repository; the
repository adds its own, the paths that trigger a release among them.

**A check or status that is not green forces `high`, one still pending or running included**,
because an identity allowed to bypass branch protection can merge past it.

**A pending lydite referral is not a failing check.** It leaves the level alone and is reported
beside it: a referral is a question lydite puts to a person, which a rating does not answer.

**`agtk pr merge` refuses while a referral is pending**, whatever the level. `agtk` never answers
one.

**Mergeability is not a risk.** It is a rule of the repository that some identities may bypass, and
it says nothing about the change.

**The maximum, the dangerous paths and the assessment's model and prompt are a `merge:` block in
the entry manifest**, `.agentic-toolkit/manifest.yaml`. It is read from the tip of the branch the
change lands on, as ADR 0054 reads the merge policy. The maximum is `low` or `medium`: a `high` rating always
needs a person, so no repository setting switches a built-in floor off. A repository with no
`merge:` block is not merged by the command.

**`agtk pr merge` merges with the caller's token, and only the head it rated.** GitHub applies that
identity's rights and bypass rules, and the review App, which approves, does not also merge.

## Considered options

**Binary hard stops beside a graded level** (ADR 0053). Rejected: the facts are themselves the
risk of merging, and one rating answers both.

**A manifest of its own for merging** (ADR 0054). Rejected by the maintainer: the settings belong
in a manifest the repository already has.

**Merging as the review App, directly or through the Relay.** Rejected: one credential would review,
approve and merge.
