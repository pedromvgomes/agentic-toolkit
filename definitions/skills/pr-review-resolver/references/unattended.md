# Unattended mode

Read by `pr-review-resolver` before Phase 1 of a run invoked with `--unattended`.

Invoked with `--unattended`, the skill runs with nobody at the keyboard. A loop such as
`review-pull-request` passes it, and a person asking to address comments never gets it by
default. The phases below still apply, with these differences:

- **Every unresolved thread is handled**: agtk's, bots', and people's. A thread whose latest
  comment is already a reply from this session's `gh` user has been answered, and is skipped.
  Under `--checked-authors`, nothing is handled while any unresolved thread holds a comment
  from an author that is not checked, a thread whose comments are all by `lydite[bot]` excepted,
  and a review summary or conversation comment from one is never read, as "Checked authors"
  says.
- **A lydite surviving-mutant thread is fixed and gets no reply**, as "Lydite mutant threads"
  says.
- **Phase 2 asks nothing.** Assess every finding as usual, then act on the assessment yourself:
  - `Valid concern` or `Partially valid`: fix it.
  - `Not applicable`: reply with why. On a thread `agtk code-review` opened, the reply starts
    with the line `agtk: false positive: <reason>` and names the scenario and the code that
    makes it impossible.
  - A finding you can neither fix nor refute: reply saying so, with no marker, and leave the
    thread for a person.
  - `Already addressed`: reply naming the commit that addressed it.
  - A person's question gets a direct answer.
  - A request you cannot carry out inside this change gets a reply saying so and why.
- **Phase 3 is skipped.** Do not enter plan mode and do not wait for approval. The backlog item that
  started this work was the approved plan, and a loop that blocks on a person every pass is not
  a loop.
- **Phase 4** runs the project's own checks before anything is committed. A fix that breaks
  them is dropped, not pushed, and its thread gets a reply saying the fix was attempted and
  what failed.
- **Phase 5**: one commit, a push, a reply on every thread handled except a lydite mutant
  thread, and every reply verified (5.4). Then **stop**:
  - Never resolve a thread. Resolving is a person's act, and it is what approval waits for.
  - Skip 5.5: the loop's next pass is the re-review.

End with the Phase 5.4 table, a list of every thread left for a person (a reply with no marker),
and a separate list of every `agtk: false positive` marking you
posted, with its reason. Whoever resolves those threads is agreeing with you, so they need to
see each one. Under `--checked-authors`, add the **not read: unchecked author** list "Checked
authors" describes, with each item's link and nothing of its text.
