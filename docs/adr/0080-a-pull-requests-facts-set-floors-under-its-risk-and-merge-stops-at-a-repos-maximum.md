# A pull request's facts set floors under its risk, and merge stops at a repo's maximum

Supersedes `docs/adr/0053-a-merge-verdict-is-hard-stops-then-a-graded-risk-level.md`. Amends
`docs/adr/0054-merge-policy-is-read-from-the-base-ref-and-a-repo-opts-in.md` for where the merge
settings live, `docs/adr/0055-the-factory-finishes-a-pull-request-apart-from-the-session-that-wrote-it.md`
for what the finishing step runs, and `docs/adr/0019-a-token-reads-a-pull-request-and-never-posts.md` for the one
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
review App the repository names, submitted after the base branch was last changed or force-pushed,
a change to a dangerous path, and a changed file whose contents the model
is not given: a binary file, one whose diff is not valid UTF-8 or holds a NUL byte, which the change's author chooses, a submodule, whose diff is only
the commits it names, a Git LFS pointer, whose diff is only the pointer, or a diff too large to give whole. Changing the base or force-pushing it keeps the head and its
reviews but gives the pull request another diff, so an approval from before it, or from the same
second, does not count. CI workflows and actions,
`.lydite/`, the entry manifest and the assessment prompt are dangerous in every repository; the
repository adds its own, the paths that trigger a release among them.

A lydite thread nobody else answered is not counted, as `agtk pr wait` does not count it. Having no
approval to check, as in a repository with no `merge:` block, which is where the review App is
named, forces `high` too.

**A check or status that is not green forces `high`, one still pending or running included, as does
a commit with none**,
because an identity allowed to bypass branch protection can merge past it. A head whose only checks
were skipped counts as having none, since nothing ran on it. A check of a `pull_request`
workflow run created before the base branch was last changed or force-pushed, or in the same second,
unless a newer run replaced it, forces `high` too: it tested the head against the old base.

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

**The rating is the command's JSON output.** The review App also posts it as a comment, through the
Relay where the machine holds no registration, as a record for people. Nothing reads it back, and a
comment that cannot be posted does not change the rating. A relayed one is computed by the caller
(ADR 0055), so it is worth what whoever holds the Relay's credential is worth.

## Considered options

**Binary hard stops beside a graded level** (ADR 0053). Rejected: the facts are themselves the
risk of merging, and one rating answers both.

**A manifest of its own for merging** (ADR 0054). Rejected by the maintainer: the settings belong
in a manifest the repository already has.

**Merging as the review App, directly or through the Relay.** Rejected: one credential would review,
approve and merge.
