# The Factory finishes a pull request apart from the session that wrote it

Amends `docs/adr/0006-the-judge-decides-agtk-transmits.md` for who may type the approval, and
`docs/adr/0020-a-relay-posts-as-the-app-from-a-separate-repository.md` for what makes a relayed
post trustworthy.

A merge without a person needs an approval, a thread resolution and a risk assessment that no
person typed. A relayed post is caller-computed: the Relay posts whatever body it is sent, under
the App's real identity. With a person at the merge that was accepted. Without one, a session that
could dispatch the Relay could post a clean review, a `low` assessment or an approval for its own
pull request, and the App's login would prove only who posted, not who computed.

## Decision

**A pull request is finished by the Factory's finishing step, a different process from the session
that wrote the change.** It runs, in order: a fresh review of the whole change at the current head,
resolution of the App's threads on that review's evidence, approval, `agtk pr assess`, `agtk pr
gate` and the merge. It runs as script Steps of a workflow, so no model session types the approval,
and the models it runs are inside `agtk code-review` and `agtk pr assess`.

**Only the finishing step holds the Relay dispatch credential for approval, thread resolution and
assessment.** The implementing session keeps its review loop, whose results are working state: the
newest complete review of a head wins, so the finishing step's review supersedes whatever the
implementer posted, and an approval is granted only by the existing check on that review.

**The Relay gains an action for each new write**, a thread resolution and an assessment comment,
and so does the Relay's own repository's workflow. The Relay runs a released `agtk`, so those
actions are exercisable once a release carries them.

## Considered options

**A person keeps typing the approval.** Rejected: no merge would be unattended, and the risk level
would grade only changes a person had already approved.

**The model runs on the Relay**, so nothing is caller-computed. Rejected, as 0012 and 0020 rejected
it: it needs a model credential on a repository that exists to hold none.
