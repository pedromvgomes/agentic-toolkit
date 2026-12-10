# The App resolves the threads it opened, on evidence

Amends `docs/adr/0029-a-pull-request-is-waited-on-by-agtk-not-by-the-session.md` for who resolves a thread.

Approval waits for every comment thread to be resolved, and resolving was a person's act: the
fixer answers a thread and never resolves it. A Factory that cannot resolve a thread cannot reach
approval, so no pull request it opens could merge without a person clearing threads by hand.

## Decision

**A thread is resolved by its author.** The App resolves the threads of its own findings; a thread
a person wrote is resolved by that person, and the Factory never touches it. The resolution is
made as the App, through the App registration or the Relay, since no token-backed client may
write.

**The App resolves a thread only on evidence the fixer cannot supply for itself**, in three cases:

- **Fixed:** a complete review of a later head, read over the whole change and not only what
  changed since an earlier pass, no longer reports the finding's fingerprint.
- **False positive:** a person with write access has answered the thread with the `agtk: false
  positive` marking.
- **Green:** the finding is GREEN. The fixer never triages GREEN, so no claim of the author's is
  involved, and GREEN obliges only that its thread be resolved.

A deferral, a prompt-injection finding and an AMBER or RED finding without evidence are never
resolved by the App; each stays unresolved for a person.

Fixed evidence is a review read over the whole change, so the chain of earlier reviews ends at it
and no finding is carried past it. Each round of fixes before resolution costs one whole-change
review.

## Considered options

**Resolve every thread the fixer has answered.** Rejected: the answer is the author's own claim, so
a mistaken fix, or text in the diff that persuades the fixer, would clear its own finding and the
review would be grading its own repair.
