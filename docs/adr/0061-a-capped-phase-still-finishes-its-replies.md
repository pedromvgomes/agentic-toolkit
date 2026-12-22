# A capped phase still finishes its replies

Amended by `docs/adr/0063-a-finding-is-weighed-before-it-is-fixed.md` for the `unreliable` phase, which is `rejected`.

Amends the Dismissal check of
`docs/adr/0043-the-fixer-triages-findings-and-the-reviewer-is-one-run-per-provider.md` and the
cap of `docs/adr/0052-the-triage-pass-ceiling-is-ten-and-the-default-five.md`, which it does not
supersede: the cap's default, its ceiling and who raises it stand as that record settles them.

A dismissal's reply on a pull request waits for the Dismissal check. A check that runs only
before a phase ends clean deadlocks every other ending: a phase that reaches its pass cap, or
stalls, ends without it, so every dismissal made along the way stays unchecked and its thread
unanswered. Approval waits on those threads, so the owner is handed a pull request they can
neither approve nor reason about: the threads say nothing, the ledger's account lives outside the
pull request, and the only way on is to raise the cap and pay for more passes whether or not the
change needs them. A ledger that holds no GREEN remark cannot say what each pass raised either.

## Decision

**The cap, a stall and left for a person end the reviews, never the work.** No further pass is
run, and everything else the phase owes still happens before the loop stops.

**The Dismissal check runs when a phase would end `capped` or `stalled`.** `agtk code-review loop
status` answers `check`, with `then` naming the ending and that ending's own list. Once the
verdicts are recorded the phase answers the ending, never `clean`. A dismissal the check
overturns at the cap is fixed, and the fix is one more commit no review has read, listed as
unreviewed. Only an `unreliable` phase never reaches the check, because nothing in its last step
can be trusted.

**Replies are never withheld for want of passes.** Every dismissal the check agreed with, every
deferral, every fix and every other waiting thread gets its reply before the loop stops. A thread
left waiting for want of a reply at the end of a loop is a defect of the loop, and is reported as
one.

**The ledger records GREEN remarks.** Each pass records every GREEN remark its review reported
that has a thread, with no decision, ending `left`, `noted` or `fixed`, where `fixed` names a commit inside the
pass's own range. A remark takes no part in what the phase does next, the Dismissal check or what
stands accepted. The sweep of GREEN remarks runs after the pass is recorded, so a swept remark is
recorded `left`.

**The owner's account is one comment on the pull request.** `agtk code-review loop report
--phase <phase>` prints, without writing anything, a markdown account of the ledger: the outcome,
each pass's RED, AMBER and GREEN findings and how each ended, the unreviewed commits, the
dismissals and deferrals with the check's verdicts, the accepted and standing findings, and the
command the owner runs next. When a `pr` phase ends anything but clean, the loop posts it as one
conversation comment marked `<!-- agtk:loop-report pr -->`, after the check and the replies, and
updates that comment in place whenever the ledger changes again. Only a comment carrying the
marker and written by the loop's own account is updated. Before a pull request exists, the same
text is the local loop's report.

**A capped or stalled review loop on a pull request is not a halt.** `implement-backlog-item`
goes on to make the pull request mergeable and reports the review as not clean, linking the
comment. The owner reads it and decides whether to merge as it stands or to raise the cap with
`agtk code-review loop raise`, after which running `review-pull-request` again takes the next
pass.

## Considered options

**Raise the cap automatically when a phase reaches it with dismissals unanswered.** The loop
would take one more pass to reach a clean exit and its check. Rejected: the cap exists because a
change that keeps needing passes is not converging, and a pass taken to work around it spends
the owner's money on a decision nobody made. The replies need the check, not another review.

**Let the skill run `agtk code-review loop raise`.** The loop could raise the cap itself when it
judged the change close. Rejected: raising the cap is the owner's decision (ADR 0052), kept out
of the pre-approved commands so a Fixer steered by the text it triages cannot raise its own cap.
The comment names the exact command for the owner instead.

**Post the account as a review, or edit the pull request's description.** Rejected: a review
opens a new thread for approval to wait on, and the description is the author's text, which the
loop does not own. A conversation comment is the one surface that blocks nothing and is the
loop's own to update.

## Consequences

- A pull request whose loop ended capped or stalled carries an answer on every thread and one
  comment saying what stands, so the owner can approve and merge it without reading the ledger.
- An overturned dismissal fixed at the cap ships unreviewed unless the owner raises the cap; the
  comment lists it among the unreviewed commits so the choice is visible.
- Reading the pull request's comments and updating the account go through `gh api`, which is
  never pre-approved, so where nobody has allowed it those calls prompt.
- The marker is text anybody can write; matching on the author as well keeps the loop from
  editing someone else's comment, and it never deletes one.
