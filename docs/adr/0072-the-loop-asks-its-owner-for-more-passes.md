# The loop asks its owner for more passes

Amends who raises a cap, and how, under `docs/adr/0052-the-triage-pass-ceiling-is-ten-and-the-default-five.md`,
what a capped phase leaves its owner under `docs/adr/0061-a-capped-phase-still-finishes-its-replies.md`,
and what the loop asks under `docs/adr/0068-the-review-loop-redesigns-then-asks-its-owner.md`.

A cap only a terminal can raise needs its owner at a checkout of the branch. An unattended run has nobody
there, so the decision, which is one word, costs the most in the runs meant to cost the least.

## Decision

**A pull-request phase that ends `capped` asks its owner on the pull request**, as an Owner question.
`agtk: more` gives it two passes, never past ten: one reviews the commits no review has read, and one
reviews what that changes. `agtk: stop` ends the loop.

**It is an offer, and nothing waits for it.** ADR 0061 makes a capped phase finished: its replies are
posted and the owner decides from the report. So `agtk pr wait` does not count the question as open, the
pull request is not labelled `agtk:needs-human` for it, and no answer is needed to leave the change as it
stands: the owner resolves the thread and approves under the usual checks.

**The cap is asked about only when nothing else is.** An answer about a bug gives the passes it takes, and
a loop whose owner may still stop it is not to spend a pass meanwhile.

**Questions reach the relay in as many dispatches as their size takes.** GitHub bounds what one dispatch
carries, and a set of questions past the bound is refused however often it is sent.

`agtk code-review loop raise` stays, at a terminal only. It is the one way to raise the cap of the `local`
phase, which asks nothing.

## Considered options

- **Let `loop raise` run without a terminal, behind a permission prompt.** An unattended run has nobody
  to answer the prompt. Rejected.
- **Raise the cap without asking.** ADR 0052 and ADR 0061 refuse it, and the reason stands. Rejected.
- **Let the answer name how many passes.** Two is what reviewing fixes takes, and the owner is asked again
  at the next cap. Rejected.

- **Wait for the answer, and give "leave it as it stands" an answer of its own.** The loop then has to
  know when such an answer still holds as commits land after it. Rejected.

## Consequences

- The open thread holds Approval until a person resolves it.
- An answer starts nothing by itself: the loop applies it when it is run again.
- While the loop runs as its owner's account, a reply it writes counts, as ADR 0068 says of every answer.
  The ceiling of ten bounds what that gains.
