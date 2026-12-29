---
name: review-implementation
description: |
  Review a branch and fix what comes back, repeatedly, until a pass leaves nothing to fix or the cap is reached. Runs
  `panel-code-review` on the local target as a review only, triages every finding (fix, dismiss with cited evidence, or
  escalate), applies the fixes, and reviews only the fix commits next time, with a five-pass cap by default and one Dismissal check
  before it calls the branch clean. Trigger on "review and fix my branch", "review until clean", "loop the review",
  "fix what the review finds", and as the step `implement-backlog-item` runs after its last task lands.
requires:
  - skills/panel-code-review
  # The triage contract and its checker live in this skill's directory.
  - skills/pr-review-resolver
  - agents/review-triager
  - agents/dismissal-verifier
  - agents/task-implementer
  - instructions/caller-named-tools
---

# Review implementation

Review the branch with `panel-code-review`, have the **Fixer** triage and fix what it found,
and review the fix commits again. Stop when a pass leaves nothing to fix and the **Dismissal
check** agrees, when the loop stops moving, or at the cap (five passes by default) — whichever
comes first.

This skill owns the **loop** before a pull request exists, and nothing else. The review is
`agtk code-review`'s: no prompt, roster or severity ladder lives here (ADR 0011). How a finding
is triaged, what a dismissal needs, how an escalation is settled, the ledger, the checker and
the stopping rules are all defined once, in `pr-review-resolver/references/triage.md` (paths are
relative to the rendered skills directory, `.claude/skills/` or `.agents/skills/`). **Read that
file before the first pass**, and follow it with phase `local`; this file only says how the
loop drives it. Its checker is `agtk code-review triage`, run from the repository root: it is
built into agtk, so a change under review cannot replace it, and it is the one form the settings
pre-approve.

## Arguments

- `--max <n>` — a cap other than the default 5, from 1 to 10. A change that keeps needing passes
  is not converging, and spending more on it hides that rather than fixing it: the default stops
  at five, a person raises it knowingly, and never above ten. It sets the cap of a phase `begin`
  creates; the cap of a phase already under way is raised only on the owner's word: when they ask,
  run `agtk code-review loop raise --phase local --max <n>`, and never run it unasked.
- `--base <branch>` and `--rules-base <branch>` — for a stacked branch: the branch below this one,
  and the branch the stack lands on. Both or neither: given one alone, say so and stop. Pass 1 hands
  both to `panel-code-review`; once it is recorded the ledger holds the bases.
- `--dry-run` — run one pass and its triage, report, fix nothing, record nothing. For seeing
  where a branch stands.

## What counts as a defect

RED and AMBER, at the severity the finding shows. `CONTEXT.md` defines both as defects that
differ in the strength of the claim rather than in what they oblige, so the loop triages them
alike. GREEN is a remark: it is never triaged and never keeps the loop running, but the
Fixer fixes the small, certain ones (a comment, a doc line, a typo, an unexported name) as `triage.md`'s
"Sweeping GREEN remarks" says; the rest are listed in the report as left.

The default panels have no validator and no judge, so a finding arrives as the reviewer filed
it. Only a custom review manifest that names a validator can mark one `unverified`, and then its
lowered severity is the one it counts at.

## What each pass looks at

**Pass 1 reviews the whole change** — everything on the branch, against the base it will merge
into (with `--base`, everything above the branch below). This is the pass that has to see every line, because nothing else in the flow gives the
branch an independent reading: the coordinator read each task's diff as it landed, and that is
the same model that accepted it.

**Every later pass reviews only what changed since the pass before it**: the fix commits that
pass landed, from the HEAD it began at to HEAD. `begin` prints them as `review_base` and
`began_at`, and `origin_base`: the base pass 1 judged each finding's **Origin**
against. A later pass passes `origin_base` as `--origin-base`, so code the branch added before the
fix commits is still judged introduced rather than pre-existing, and an introduced RED is never
deferred. On a stacked branch `begin` also prints `rules_base`, where the review rules are read,
and a later pass passes it as `--rules-base`. The rest of the branch was read one pass ago, and the reviewer is
never handed what earlier passes found or dismissed: a dismissed finding is not raised again
because the fix commits do not touch it.

## The loop

Commit everything before the loop starts: each step begins from a clean worktree, so every
change a pass makes is a commit the checker can account for. When `status` answers `open` with
`violations`, first correct the refused report as `triage.md`'s "Correcting a violation" says, with
no new review or triage. Then, each pass:

1. `agtk code-review loop begin --phase local [--max <n>]`, passing `--max` only when the
   owner gave it. On a phase already under way it refuses a `--max` above the phase's cap: stop
   and ask the owner whether to raise it: on their yes run
   `agtk code-review loop raise --phase local --max <n>`, and never run it unasked. It snapshots HEAD, and reports `ledger_state`: `lost`, or `created` when this
   phase was already under way, means the ledger was lost — the phase restarts at pass 1 and the report says so.
   On a lost ledger a `--max` above 5 is clamped to 5 and reported as `max_clamped_from`: ask
   the owner whether to raise it.
2. Invoke `panel-code-review` with the **local target** and `--no-fix`, its JSON saved to
   `local-pass<N>-review.json` in the ledger's directory: the whole branch on pass 1,
   `--base <review_base> --head <began_at> --origin-base <origin_base>` after that, all three
   from step 1's `begin` output (`--origin-base` only when it prints one, and the whole branch
   when `review_base` is null). A whole-branch review also takes the invocation's `--base` and
   `--rules-base` when given. A later one adds `--rules-base <rules_base>` whenever `begin` prints
   `rules_base`, and never the invocation's branches beside a `review_base`. It
   is a review only; `--auto-fix` is for a person at the keyboard. Say "my branch" so the target
   resolves without a question: an open PR must not turn this into a PR review, because a PR
   review posts, and this loop happens before anything is published.
3. If the run reached no verdict, stop (see "Stopping").
4. Dispatch `review-triager` with this pass's RED and AMBER findings, the accepted findings as `triage.md`'s "The
   same risk in a later pass" says, and the output of
   `git diff --name-only <origin_base>..HEAD`, nothing else. When there is a rules base (`rules_base`
   in the review's JSON or in `begin`'s output), add the list of `<rules_base>..HEAD`: a file a lower
   branch of the stack wrote is the change's own for no-gain and accepted-risk evidence, while each
   finding's origin stays judged against `origin_base`.
5. Read `chains` in `agtk code-review loop status --phase local`: a finding on a fix already corrected
   once takes a redesign. Settle every escalation and apply every fix, one `task-implementer` at a time, running the
   project's own checks and committing each fix — "Resolving an escalation" and "Applying
   fixes" in `triage.md`.
6. `agtk code-review triage record --phase local --findings <review.json> --report <report.json>`.
7. `agtk code-review loop status --phase local`, and act on `next`.

When `next` is `check`, run the Dismissal check as `triage.md` describes, then read `status`
again. A `check` with `then` `capped` or `stalled` runs it all the same: the phase answers that
ending once the check is recorded, and never `clean`. When `next` is `review` and the printed `passes` plus one is less than `max`, sweep this
pass's GREEN remarks as `triage.md`'s "Sweeping GREEN remarks" says, after step 7 and before the
next pass's `begin`, so the next pass reviews the sweep commits with the fix commits and a pass
remains after it. On any other `next`, or on `review` with `passes` plus one at or above `max`,
sweep nothing and report every GREEN remark as left, with the reason that section gives. Run the passes one at a time. Two reviews of the same branch at once read different
trees, because the first one's fixes land while the second is reading.

With `--dry-run`, steps 1, 5, 6 and 7 are skipped and the run ends once it has reported the
triager's decisions as they stand, whatever `next` a saved ledger holds. A dry run has no
`began_at`, so it takes `git rev-parse HEAD` before step 2 and uses it in place of `began_at` for
the unreviewed commits. It saves its review and triage as `local-dryrun-review.json` and
`local-dryrun-triage.json` in the ledger's directory, never as a pass's file.

## Stopping

Checked in this order:

**No verdict.** The run could not look — a reviewer that failed to answer, an engine that could
not start. Stop immediately and say so. A run that could not look and a run that found nothing
both report zero defects, and only one of them means the branch is clean; treating the first as
the second is how a review silently stops being one.

**Rejected.** `next` is `rejected`, or `record` exited 1 and the first line of stderr is
`triage rejected:`. Stop, report the reason and any violations and ask the owner; never proceed on that pass and
never re-run it for a different answer. When the first line is `refused:`, nothing was recorded
and the step stays open: correct the report and retry as `triage.md`'s `refused:` bullet under
"The checker" says.

**Clean.** `next` is `clean`: a pass left no finding to fix — it found none, or dismissed all of
them — and every dismissal has been through the Dismissal check. This is the outcome the loop is
for. An all-dismissed pass is a clean exit, not a stall.

**Stalled.** `next` is `stalled`: a decided fix landed no commit, so the same finding stands
with nothing changed. The next pass reads only fix commits and would never see it again. Stop,
report the standing findings, and say the loop stalled rather than that it was capped — the two
call for different things from whoever reads it.

**Capped.** `next` is `capped`: the last pass the cap allows landed fixes no review has read.
Stop and report them. With a person present, ask whether to raise the cap: on their yes run
`agtk code-review loop raise --phase local --max <n>` and go on with the loop; never run it unasked.
With nobody present, ask nothing: report that command and return to the caller.

The loop reaches stalled and capped through the Dismissal check whenever a dismissal or deferral
awaits it: `status` answers `check` with `then` first, and the check runs before the stop, as
`triage.md`'s "The Dismissal check" says. The cap ends the reviews, not the check.

**Left for a person.** `next` is `left`: nothing else is left to do, and a
`security:prompt-injection` finding stands, which the Fixer never dismisses or fixes. Stop, name
each by file and line, and say the branch is not clean: a person decides what it takes.

**Carried.** `next` is `carried`: nothing else is left to do, and a finding stands that a redesign did
not close, as `triage.md`'s "When a fix keeps causing findings" says. Stop, name each by file and
line, and say the branch is not clean. It is not a stall: the finding is not tried again here.

**Dry run.** With `--dry-run`, the run stops once it has reported the triager's decisions, as
"The loop" says. It records nothing and reads no `status`.

**After a stop that is not clean.** `stalled`, `capped` and `left for a person` end the loop's
reviews and nothing else. An acceptance comes before `record`, in the step that decides the finding, as
`triage.md`'s "Acceptance by the owner" says: one recorded after a `stalled` step does not reopen
the phase. If the owner then asks for work by hand, such as fixing a finding, what the
ledger still takes is decided by what `status` prints as `next` after each commit made by hand,
whatever the stop:

- `review`: the commit is reviewed by a pass of its own, delta only, opened with `begin`.
- `capped`: `begin` opens no pass until the cap is raised: ask the owner, and on their yes run
  `agtk code-review loop raise --phase local --max <n>`; never run it unasked. Until then, list each commit made by hand under "Unreviewed commits", and report the
  work as hand-run and the branch as not done. A `max` already at 10 cannot be raised, so its
  commits stay listed.
- `stalled` or `rejected`: `begin` opens no pass and `record` takes no report,
  so no commit made by hand can be reviewed through the ledger. List each under "Unreviewed
  commits", report the work as hand-run and the branch as not done.
- Every finding is recorded in the ledger where a step is open to take it, and otherwise listed in
  the report as unrecorded.
- The report says the loop was resumed by hand, why, and what the ledger could not hold.

Work by hand never ends with "done" while a commit is unreviewed.

## Reporting

One line per pass: the pass number, the panel that ran, how many RED and AMBER findings it
reported, how many were fixed, dismissed and escalated (with each escalation's outcome), and what
it cost, from the engine's own record — do not estimate it. Under it, one line per finding the
pass fixed saying how its `Fails when:` scenario was closed — the change that makes it
impossible — and the test that would fail if it returned. A fix that cannot say both has not
closed the scenario.

Then the dismissals: each with its finding, its `path:line` evidence and its reason, marked
**not worth fixing**, **no gain** or **no repro** where it is one, and the Dismissal check's verdict. Then the
roles the session played itself, if any; whether the ledger was lost; the outcome; and the total
spent across every pass. A loop is the one place where the cost of a review is not obvious from
a single number, and somebody deciding whether to raise `--max` needs it.

- **The stop, by name.** Say which condition in "Stopping" ended the loop (`clean`, `stalled`,
  `capped`, `carried`, `no verdict`, `rejected`, `left for a person` or `dry run`) and quote the
  `next` value that `agtk code-review loop status --phase local` printed when it ended, with
  the list it printed beside it: `standing` for `stalled` and `left`, `unreviewed` for `capped` or `stalled`. A
  stop reached before its pass read `status`, such as no verdict, says that pass read no status;
  a dry run reads no status, so it quotes no `next` or `standing` and does not continue. A loop
  that stopped for any other reason did not finish: it says what it was doing and continues, or
  reports that it could not continue and why. The loop never stops because a pass found
  "little", because the cost is rising, or because a repeat finding looks accepted.
- **The loop's account.** On any outcome but clean, run
  `agtk code-review loop report --phase local` and include the text it prints: the per-pass
  counts of RED, AMBER and GREEN findings and how each ended, the unreviewed commits, the
  dismissals and deferrals with the check's verdicts, and the command the owner runs next. Before
  the pull request nothing is posted; this text is the account the owner reads.
- **Unreviewed commits.** List every commit on the branch that no review has read, with its
  subject, taken from `git log <began_at>..HEAD` with the `began_at` printed by the `begin` of
  the last pass whose review reached a verdict: `begin` refuses modified tracked files, so that
  review read that commit. When no pass reached a verdict, list every commit since the merge base
  with the base the branch will merge into. When none, say so. A loop that ends with unreviewed
  commits says "ends with unreviewed commits" in the outcome, and is never reported as done, even
  when the last review was clean.

## When the loop does not end clean

Stalled, capped, carried, left for a person, rejected and no verdict all mean the same thing: the
branch is not clean. Say which findings stand, with their file and line, include the loop's
account, and stop reviewing.

None of them prevents a pull request. The ledger keeps what the loop left open, and the pull
request's first review posts it as findings like any other, with their history, where they block
approval ("What the local phase leaves open" in `triage.md`). So tell a caller that the pull request
may open and that the branch is not clean, never that it is ready. This skill opens none itself.
Between this loop and the pull request, rebase, reset and amend nothing the ledger recorded: that
loses the ledger, and the findings with it.

## What this skill never does

It never reviews a pull request. `panel-code-review` does that, and posts when it does; this
loop exists on the other side of that line, and a flag that crossed it would make every pass
publish. The loop on the published side is `review-pull-request`.

It never approves anything, and never resolves a **Comment thread**.
