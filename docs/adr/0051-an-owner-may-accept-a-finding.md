# An owner may accept a finding

Amends the triage contract's outcomes alongside
`docs/adr/0046-a-finding-carries-its-origin.md`, which it does not supersede: an introduced RED is
still never deferred.

A review loop has three ways past a real defect: fix it, defer it to an issue when its fix lies
outside the change, or leave it standing. An introduced RED can only be fixed. When the owner of
the change knowingly decides to live with one, there is nothing the loop can record: each pass
decides a fix the owner will not make, the fix lands no commit, and the phase ends `stalled`
however many times it runs. The owner's decision exists only in the conversation, and the
loop's record says the change failed to converge when it did what its owner asked.

## Decision

**An owner may accept a RED or AMBER finding of either origin**, an introduced RED included. An
acceptance never covers a GREEN remark, which is not triaged, or a prompt-injection finding,
which is only ever left for a person. An acceptance covers the pass it was recorded in: a later
pass that reports the same fingerprint needs the owner's acceptance again. An
**Acceptance** names the risk that remains and an open issue tracking the fix, or `none`. Its
outcome is `accepted`, which is not `unfixed`, so it never stalls the phase, and the Dismissal
check does not judge it: the owner's decision is not a claim about the code.

**The owner records it, not the Fixer.** The owner runs
`agtk code-review accept --phase <phase> --fingerprint <fingerprint>`, which writes an
acceptance record into the phase's ledger. The command is not pre-approved: it raises a
permission prompt, as `agtk code-review approve` does. The repository's settings pre-approve the
whole `agtk code-review triage` group so the loop can run unattended, so a step the Fixer could
take inside that group is one it can take without anyone seeing. A separate command outside that group
prompts. The prompt shows only the phase and the fingerprint, and the command checks the
fingerprint against no review, so a session that asks the owner about one finding and runs the
command for another misdirects the acceptance. The owner compares the prompt's fingerprint with
the finding's in the review JSON before approving, or runs the command themselves by typing
`! agtk code-review accept ...` in the session. The Fixer asks the owner, and records `accept` in
its report only for a fingerprint the ledger holds a record for; `triage record` refuses an
`accept` decision with no record: the step is not recorded and stays open, so it is recorded
again once the owner's acceptance is in the ledger. The refused claim is noted under
`refused_acceptances` and listed by `loop status`, and the refusal asks for the owner without
naming a command, so the session reading it is not handed the owner's step. The report's `accepted_by`
quotes the owner for the reader and establishes nothing.

**Owner acceptance is trust-based.** The record raises the bar and leaves an audit trail; it is
not an unforgeable boundary. The `refused_acceptances` note is part of that trail and is as
editable as the record.

**An accepted finding still blocks approval.** Its thread gets a reply starting
`agtk: accepted by owner:` and no `agtk: false positive` line, so one at or above the approval
floor keeps `agtk code-review approve` waiting. A phase of fixed, dismissed, deferred and
accepted findings is clean for the loop and not approvable; approving over an accepted finding
is a person's call.

## Considered options

**Let an introduced RED be deferred.** ADR 0046 refuses it so a regression the change made is
never moved out of the change by the agent that made it. Deferral is the Fixer's decision, and
reopening it to introduced REDs would hand that decision back to a model. Rejected.

**Record the owner's words as `accepted_by` free text in the report, and have the checker
require it.** The report is written by the Fixer, a model; a quoted sentence is something it
can write whether or not the owner said it. The checker could only test that the field is
non-empty. Rejected for a record only a prompted command writes.

**Make `reviewapprove` clear a finding whose thread carries an acceptance reply.** The loop
posts its replies as an account with write access, so an acceptance reply would clear approval
for the very loop that wrote it, and a finding the owner never saw could be approved past.
Rejected: approval keeps reading only the false-positive marking and a resolved thread answered
by someone who can push.

## Consequences

- An introduced RED the owner accepts in the step that decides it ends the phase clean rather
  than stalled, and the report lists it with its risk. The Fixer asks the owner before recording
  that step. Once a step records the finding `unfixed`, the phase is `stalled`, and an acceptance
  recorded afterwards does not reopen it.
- Every accepted finding at or above the approval floor is reported as blocking approval, on a
  pull request with its thread's link; the pull request needs a person to approve over it.
- The record lives in the phase's ledger. The `pr` phase's is `loops/<branch>/pr.json` on the branch
  `agtk-state` of `origin`, which any session that can push can write. The `local` phase's is
  `<git-common-dir>/agtk-review-ledger/<branch>/local.json`. In an ordinary clone, which every cloud session is, that is under `<repo>/.git`, inside the
  session's working directory, and the Fixer writes deferral bodies into the same directory. A
  session whose file edits are auto-approved can write an acceptance record with no prompt, and
  the checker cannot tell it from the command's.
- An accepted finding at or above the approval floor still blocks `agtk code-review approve`,
  because approval reads only the false-positive marking.
