# A finding is weighed before it is fixed, and a rejected report stays correctable

Amends the triage of `docs/adr/0043-the-fixer-triages-findings-and-the-reviewer-is-one-run-per-provider.md`,
the always-guarded list of `docs/adr/0060-a-defense-is-proportionate-to-what-an-attacker-gains.md` and
the exception `docs/adr/0061-a-capped-phase-still-finishes-its-replies.md` makes for an `unreliable` phase.

A loop that fixes every scenario the code allows adds code on every pass, and the next pass reviews
that code. On one pull request, about 37 of the 47 findings raised after the second pass descended
from two inputs nobody supplies. Separately, one incomplete report ended a phase for good, however
sound the work it described.

## Decision

**Triage decides whether a finding is worth fixing before anything is fixed.** It is when both hold:
a caller in the tree, an input from outside the program or a public API's documented use can trigger
it in the code as it ships, and somebody loses something by it. The test covers security findings. A
reachable finding that leaks, corrupts or bypasses access is always fixed. Anything else is a
Dismissal with cited evidence, which the Dismissal check re-reads. A failed fix is never evidence
that a finding was not worth fixing.

**Only triage closes a finding for want of reach.** A reviewer states the reach it found and keeps
the severity the harm calls for, because a GREEN remark is never triaged or re-checked.

**A rejected report leaves its step open, with its judgements locked.** Never re-running a step to
get a different answer still holds, and the locks carry it: once a report is rejected, every
value in it that was itself valid stays as first given: each finding's severity, category and origin,
each `harm` other than `none`, and each Dismissal check verdict. The findings the pass's review
reported as needing a decision stay in every report; where the ledger does not hold what it reported, every finding the
rejected report named does. Any other may be left out, since it is a thread that still waits on the pull
request or another review's finding recorded by mistake. A decision may move to `fix`, or to `defer`, which the Dismissal check judges, never to a new
dismissal. A decision that rests on no valid reach or loss is not locked. An invalid value, and what the report
says was done, may be corrected. When commits the rejected report covered are no longer in the
history, the step is not reopened.

## Considered options

- **Always fix a security finding, reachable or not.** It hardens paths nobody can take. Rejected.
- **Make only the missing fix report correctable.** Every other clerical error would still end the
  phase. Rejected.
- **Reopen without locks.** An `overturn` could be sent again as `agree`. Rejected.

## Consequences

- A latent leak may be closed and become live when a later change makes it reachable. That change's
  review is what catches it.
- The locks live in the ledger, which a session can edit. They stop a careless rewrite, not a
  determined one.
