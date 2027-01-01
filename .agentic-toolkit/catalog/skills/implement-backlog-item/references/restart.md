# Restart and reconciliation

Read this when the item has a trusted progress comment (step 4), again at step 5 when the body
changed, and at a restart's first review loop for "The review ledgers".

With `AGTK_ASK_TOOL` set, a **stop** that "Every stop" in `references/stopping.md` marks `ask` under
`With a question tool` is asked first, as "An asked stop" there says.

## A restart

**In a stacked run** ("A stacked run" in `SKILL.md`, a progress comment with a `Base:` line included), read "A
restart" in `references/stacked.md` first. It takes the pull request lookup before the checks below, counts
the item's own commits from the recorded base commit instead of from the source, and says when a branch that
does not match the comment was rewritten by GitHub.

Read the table and the branch off the comment, then check each claim against git, as the run
trusts nothing it cannot see:

```bash
branch="$(sed -nE 's/^Branch: `([^`]+)`$/\1/p' "$work/progress.md" | head -n1)"
git check-ref-format --branch "$branch"
[[ "$branch" =~ ^feat/backlog-${number}-[a-z0-9-]+$ && "$branch" != "$source" ]]   # anything else → stop
git fetch origin
```

A comment decides which remote branch this run commits to and, in a stacked run, force-pushes, so the name
must be one a fresh start of this item would have derived. A name outside that pattern, or the
source itself, is **stop** (`agtk:needs-human`) however trusted its author: the branch of
another item, or the repository's own, is never this item's.

- The branch exists on neither the local repository nor the remote → **stop**: the commits the
  comment lists are not reachable.
- Where is it checked out? `git worktree list --porcelain` names a worktree holding it → `cd`
  there. The branch only on the remote → `git worktree add -b "$branch" <path> "origin/$branch"`,
  placed as in a fresh start. The current checkout is already on it → stay. Never switch the
  branch of a checkout that is on something else.
- Bring it level with the remote: `git merge --ff-only "origin/$branch"`. A local copy that
  diverged refuses → **stop**.
- Every commit the table lists must be an ancestor of `HEAD`
  (`git merge-base --is-ancestor <commit> HEAD`). A listed commit that is not → **stop**: the
  comment and the branch disagree, and which one is right is a person's call.
- Commits on the branch past the source that the table does not list (a run that committed and
  stopped before updating the comment) are matched to a task by subject, by the files
  `git show --stat <commit>` names against each task's boundary, and by the body's **State**
  section. `git log --reverse --first-parent --no-merges --format='%h %s' "origin/$source..HEAD"` lists
  them; the two flags keep a merge commit and what it brought in off the list. Where the match is not clear — a commit
  spanning two tasks, a task half-done, commits the body does not account for — **stop**: the
  resumption point is a person's call. Interactive, show the match and wait for a yes.

**Has the body changed?** Compare the comment's `Body` hash with the hash step 2 verified:

```bash
recorded="$(sed -nE 's/^Body: `([0-9a-f]{64})`$/\1/p' "$work/progress.md" | head -n1)"
verified="$(jq -r .sha256 "$work/verify.json")"
[ "$recorded" = "$verified" ] || body_changed=1
```

A missing or different hash sets `body_changed`. The verified body is trusted, so a difference
means a person with write access edited it and queued it again since this item's work was last
reconciled with it, and the work on the branch was written against a body that no longer stands.
Step 5 reconciles before any task runs, and the open-pull-request check below is skipped until it
has: a pull request open on work its item's body no longer describes is not ready to converge.

Restart from the first task whose status is `pending`, `in progress` or `rework`. A task marked `in progress` with
uncommitted changes in the tree is read through `git diff`, and the implementer is sent the task
again with it.

If every task is `done` or `dropped` and `body_changed` is unset, check for a pull request already open from the branch into the source,
from this repository:

```bash
gh api "repos/$repo/pulls?state=open&per_page=100&head=${repo%%/*}:$branch" \
  | jq -r --arg base "$source" --arg repo "$repo" \
      '.[] | select(.head.repo.full_name == $repo and .base.ref == $base) | "\(.number) \(.html_url)"'
```

The branch name is public — it is in the progress comment — so a fork can open a pull request
whose head carries the same name. Only a pull request whose head is in `$repo` and whose base is
`$source` is this item's; every other one
the list returns is ignored, never reviewed, waited on, labelled or linked.

Exactly one matches → it is `$pr`, its URL `$pr_url`, and the run skips to step 8's review loop
on it, then step 9. In a stacked run the pull request joins its stack first ("A pull request that is
already open" in `references/stacked.md`), before it is marked in review. That loop takes step 8's
argument rule: interactive,
`review-pull-request <N>`; unattended, `review-pull-request <N> --checked-authors`, for the same
reason step 8 passes `--checked-authors` to `open-pr`. Unattended, first mark the item in review,
as step 8 does, through "Changing the item's state label":

```bash
agtk backlog state "$item" --to agtk:in-review
```

The loop applies the owner's answers before its first pass, so an answer given since the last run is
carried out here. The loop's outcomes are step 8's, in `references/review.md`: clean, stalled and capped go on to
step 9, stalled and capped reported as not clean with the loop-report comment's link; no
verdict, rejected and left for a person → **stop** (`agtk:needs-human`), and an **unchecked
thread** is the same `agtk:needs-human` stop, linking each thread and never quoting its text. The loop resumes from
its own `pr` ledger, as "The review ledgers" below says.

None, with every task `done` or `dropped` → go on to step 7, which a restart that stopped before the review
re-enters. More than one → **stop** (`agtk:needs-human`, linking each), and interactive, list
them and ask which one is the item's: which to continue is a person's call.

## A changed body is reconciled first

When step 4 set `body_changed`, the table is rebuilt against the new body before anything else
runs. The old body is not available, so the table's task descriptions and the files each task's
commits touched (`git show --stat <commit>`) stand for what the work was written against:

- A task of the new body that matches a table row by description and file boundary keeps its
  status and commits.
- A task that is new, or whose description or files differ from its row, is `pending` — or
  `rework` when it already has commits, in which case the next implementer is sent the task with
  what the new body says differently.
- A row the new body no longer has is marked `dropped`. Its commits stay listed in its row and on the branch, and the
  closing report names them for a person to decide on.
- The branch's diff against `origin/$source` is read against the new body's **Goal** and
  **Plan**. What no longer fits becomes a further task, appended to the table with the files it
  touches, rated `routine` unless the change needs judgement.

Where the match between the rows and the new body is not clear, or the branch contradicts the new
goal, **stop**: which work survives an edit is a person's call. Interactive, show the rebuilt table
and wait for a yes.

Only then write the table with `Body` at the verified hash, as the one write, and go on. A run
that stops partway leaves the old hash, so the next restart reconciles again rather than
believing it is current. The open-pull-request check of step 4 now applies if every task is `done` or `dropped`,
and it is run here before step 7.

## The review ledgers

Each review loop keeps its run state in a ledger outside the worktree, one per phase: `local`
for `review-implementation`, `pr` for the loop on the pull request ("The ledger" in
`pr-review-resolver/references/triage.md`). It survives the session that wrote it, the `pr` one on every
clone and the `local` one on this clone alone, so a restart that reaches a loop reads it before running
anything:

```bash
agtk code-review loop status --phase local   # or --phase pr
```

- **A ledger for this branch** is resumed where its `next` says, as "Clean, stalled, capped" in
  `triage.md` reads it: `review` runs the next pass over its `base`..`head`, `check` runs the
  Dismissal check (with `then`, the phase then answers that ending), and `stalled`, `capped` or
  `rejected` is that outcome again, acted on as `references/review.md` says for its phase —
  never a reason to run the step over for a different answer. A `pr` phase that is `stalled` or
  `capped` has its replies and loop-report comment checked and finished first, as
  `review-pull-request`'s "Finishing a phase that is not clean" says.
- **`open` with `violations`** — the step's report was refused and is corrected, never triaged or
  reviewed again: follow "Correcting a violation" in `triage.md`.
- **`open`** without them — a step began and recorded nothing. Run that step again from its start; `begin`
  for the same step resumes it at the HEAD it began at, with `--resume` when `status` reports
  `head_moved`, so the commits made since are checked as part of that step when it is recorded.
  When `begin` refuses because the commit the step began at is not in the history, it is a pass
  `loop run` opened that holds no review: `agtk code-review loop run` restarts it at HEAD. Every
  other step whose start left the history reads `rejected`, or its ledger is lost.
- **`clean`** holds only for the head it was reached at, and `status` answers it only there: the
  loop is done, so go on to the step after it without another pass. When commits sit past that
  head, `status` answers `review` from the clean head to HEAD and the loop runs that pass, which
  counts against the cap, or `capped` when no pass is left, which is acted on as that outcome
  is.
- **A lost ledger** — absent although the progress comment or the pull request shows the loop
  under way, unreadable, or recording a head no longer in the branch's history, or, with no
  step recorded and no report refused, holding open a step that began at such a commit — is replaced by
  `begin`. A phase its owner stopped is not lost to a rewrite of the pull request's branch. A `pr` ledger that cannot be reached is not lost: the command stops with the reason. The phase restarts at pass 1 over the full diff with the pass counter reset, and the
  report, and unattended the closing or stop comment, says the ledger was lost and the phase
  restarted. A merge of the source keeps every head a ledger recorded. A stacked run's move
  rewrites every head the `local` ledger recorded, so that phase restarts. The `pr` ledger is not lost
  that way: once the pull request is open, the branch is brought current by a merge, never a rebase, unless
  GitHub rewrites a stacked branch (`references/stacked.md`). A `pr` ledger lost another way restarts the pass count,
  never the range: the engine chooses what each pull request review reads ("On a pull request" in `triage.md`).
