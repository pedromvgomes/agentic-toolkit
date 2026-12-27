# The loop asks its owner for more passes

Amends who raises a cap, and how, under `docs/adr/0052-the-triage-pass-ceiling-is-ten-and-the-default-five.md`,
what a capped phase leaves its owner under `docs/adr/0061-a-capped-phase-still-finishes-its-replies.md`,
and what the loop asks under `docs/adr/0068-the-review-loop-redesigns-then-asks-its-owner.md`.

A cap only a terminal can raise needs its owner at a checkout of the branch. An unattended run has nobody
there, so the decision, which is one word, costs the most in the runs meant to cost the least.

## Decision

**A pull-request phase that ends `capped` asks its owner on the pull request**, as an Owner question.
`agtk: more` gives it two passes, never past ten: one reviews the commits no review has read, and one
reviews what that changes. `agtk: keep` leaves the change as it stands, to be approved under the usual
checks, and `agtk: stop` ends the loop.

**The cap is not asked about beside a bug.** Every answer that lets the loop go on with a bug gives the
passes it takes, so a second question would ask the same thing.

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
- **Read a resolved thread as the decision to keep the change.** The thread is also what approval waits
  on, and answers are read over REST, which carries no resolved state. Rejected.

## Consequences

- A capped pull request carries `agtk:needs-human`, and its open question holds Approval until a person
  resolves the thread.
- An answer starts nothing by itself: the loop applies it when it is run again.
- While the loop runs as its owner's account, a reply it writes counts, as ADR 0068 says of every answer.
  The ceiling of ten bounds what that gains.
