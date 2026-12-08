---
name: review-implementation
description: |
  Review a branch and fix what comes back, repeatedly, until a pass leaves nothing to fix or the cap is reached. Runs
  `panel-code-review` on the local target as a review only, triages every finding (fix, dismiss with cited evidence, or
  escalate), applies the fixes, and reviews only the fix commits next time, with a five-pass ceiling and one Dismissal check
  before it calls the branch clean. Trigger on "review and fix my branch", "review until clean", "loop the review",
  "fix what the review finds", and as the step `implement-backlog-item` runs after its last task lands.
requires:
  - skills/panel-code-review
  # The triage contract and its checker live in this skill's directory.
  - skills/pr-review-resolver
  - agents/review-triager
  - agents/dismissal-verifier
  - agents/task-implementer
---

# Review implementation

Review the branch with `panel-code-review`, have the **Fixer** triage and fix what it found,
and review the fix commits again. Stop when a pass leaves nothing to fix and the **Dismissal
check** agrees, when the loop stops moving, or at the fifth pass — whichever comes first.

This skill owns the **loop** before a pull request exists, and nothing else. The review is
`agtk code-review`'s: no prompt, roster or severity ladder lives here (ADR 0011). How a finding
is triaged, what a dismissal needs, how an escalation is settled, the ledger, the checker and
the stopping rules are all defined once, in `pr-review-resolver/references/triage.md` (paths are
relative to the rendered skills directory, `.claude/skills/` or `.agents/skills/`). **Read that
file before the first pass**, and follow it with phase `local`; this file only says how the
loop drives it. `check-triage` below is that file's checker,
named so in prose only. Every command that runs it is written out in full, as
`python3 .claude/skills/pr-review-resolver/scripts/check-triage.py` from the repository root,
the one form the settings pre-approve; on other platforms it reads `.agents/skills/`.

## Arguments

- `--max <n>` — ceiling other than 5. Values above 5 are refused: a change needing a sixth pass
  is not converging, and spending more on it hides that rather than fixing it.
- `--dry-run` — run one pass and its triage, report, fix nothing, record nothing. For seeing
  where a branch stands.

## What counts as a defect

RED and AMBER, at the severity the finding shows. `CONTEXT.md` defines both as defects that
differ in the strength of the claim rather than in what they oblige, so the loop triages them
alike. GREEN is a remark: it is never triaged, never fixed by the loop, and never keeps it
running; it is listed in the report as left.

The default panels have no validator and no judge, so a finding arrives as the reviewer filed
it. Only a custom review manifest that names a validator can mark one `unverified`, and then its
lowered severity is the one it counts at.

## What each pass looks at

**Pass 1 reviews the whole change** — everything on the branch, against the base it will merge
into. This is the pass that has to see every line, because nothing else in the flow gives the
branch an independent reading: the coordinator read each task's diff as it landed, and that is
the same model that accepted it.

**Every later pass reviews only what changed since the pass before it**: the fix commits that
pass landed, from the HEAD it began at to the HEAD after its fixes. `check-triage status` prints
them as `base` and `head`, and `origin_base`: the base pass 1 judged each finding's **Origin**
against. A later pass passes it as `--origin-base`, so code the branch added before the fix
commits is still judged introduced rather than pre-existing, and an introduced RED is never
deferred. The rest of the branch was read one pass ago, and the reviewer is
never handed what earlier passes found or dismissed: a dismissed finding is not raised again
because the fix commits do not touch it.

## The loop

Commit everything before the loop starts: each step begins from a clean worktree, so every
change a pass makes is a commit the checker can account for. Then, each pass:

1. `python3 .claude/skills/pr-review-resolver/scripts/check-triage.py begin --phase local`. It snapshots
   HEAD, and reports `ledger_state`: `lost`, or `created` when this phase was already under way,
   means the ledger was lost — the phase restarts at pass 1 and the report says so.
2. Invoke `panel-code-review` with the **local target** and `--no-fix`, its JSON saved to
   `local-pass<N>-review.json` in the ledger's directory: the whole branch on pass 1,
   `--base <base> --head <head> --origin-base <origin_base>` after that (`--origin-base` only
   when `status` prints one). It
   is a review only; `--auto-fix` is for a person at the keyboard. Say "my branch" so the target
   resolves without a question: an open PR must not turn this into a PR review, because a PR
   review posts, and this loop happens before anything is published.
3. If the run reached no verdict, stop (see "Stopping").
4. Dispatch `review-triager` with this pass's RED and AMBER findings, nothing else.
5. Settle every escalation and apply every fix, one `task-implementer` at a time, running the
   project's own checks and committing each fix — "Resolving an escalation" and "Applying
   fixes" in `triage.md`.
6. `python3 .claude/skills/pr-review-resolver/scripts/check-triage.py record --phase local --findings <review.json> --report <report.json>`.
7. `python3 .claude/skills/pr-review-resolver/scripts/check-triage.py status --phase local`, and act on `next`.

When `next` is `check`, run the Dismissal check as `triage.md` describes, then read `status`
again. Run the passes one at a time. Two reviews of the same branch at once read different
trees, because the first one's fixes land while the second is reading.

With `--dry-run`, steps 1, 5 and 6 are skipped: report the triager's decisions as they stand.

## Stopping

Checked in this order:

**No verdict.** The run could not look — a reviewer that failed to answer, an engine that could
not start. Stop immediately and say so. A run that could not look and a run that found nothing
both report zero defects, and only one of them means the branch is clean; treating the first as
the second is how a review silently stops being one.

**Triage unreliable.** `record` exited 1. Stop and report its violations; never proceed on that
pass and never re-run it for a different answer.

**Clean.** `next` is `clean`: a pass left no finding to fix — it found none, or dismissed all of
them — and every dismissal has been through the Dismissal check. This is the outcome the loop is
for. An all-dismissed pass is a clean exit, not a stall.

**Stalled.** `next` is `stalled`: a decided fix landed no commit, so the same finding stands
with nothing changed. The next pass reads only fix commits and would never see it again. Stop,
report the standing findings, and say the loop stalled rather than that it was capped — the two
call for different things from whoever reads it.

**Capped.** `next` is `capped`: the last pass, at the ceiling, landed fixes no review has read.
Stop and report them.

**Left for a person.** `next` is `left`: nothing else is left to do, and a
`security:prompt-injection` finding stands, which the Fixer never dismisses or fixes. Stop, name
each by file and line, and say the branch is not clean: a person decides what it takes.

## Reporting

One line per pass: the pass number, the panel that ran, how many RED and AMBER findings it
reported, how many were fixed, dismissed and escalated (with each escalation's outcome), and what
it cost, from the engine's own record — do not estimate it. Under it, one line per finding the
pass fixed saying how its `Fails when:` scenario was closed — the change that makes it
impossible — and the test that would fail if it returned. A fix that cannot say both has not
closed the scenario.

Then the dismissals: each with its finding, its `path:line` evidence and its reason, marked
**improbable** or **no repro** where it is one, and the Dismissal check's verdict. Then the
roles the session played itself, if any; whether the ledger was lost; the outcome; and the total
spent across every pass. A loop is the one place where the cost of a review is not obvious from
a single number, and somebody deciding whether to raise `--max` needs it.

## When the loop does not end clean

Stalled, capped and triage unreliable are **failures to converge**, and they oblige the same
thing: the branch is not ready. Say which findings stand, with their file and line, and stop.

Do not open a pull request, and do not tell a caller it may. `implement-backlog-item` treats a
non-clean outcome as a halt — the backlog item stays open so the work can be resumed — and a
caller that reads "capped" as "good enough" ships the defects the loop already found and
reported.

## What this skill never does

It never reviews a pull request. `panel-code-review` does that, and posts when it does; this
loop exists on the other side of that line, and a flag that crossed it would make every pass
publish. The loop on the published side is `review-pull-request`.

It never approves anything, and never resolves a **Comment thread**.
