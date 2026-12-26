# Bringing the branch up to its source

Read this at step 7 when the source has moved since the work started. In a stacked run, "The move" in
`references/stacked.md` takes its place, and what it says of a conflict, the remote's commits and the pinned
lease holds there too.

The branch was pushed and the remote holds a commit the local branch lacks → **stop**: somebody
else's work is on it, and a rebase would only make the push overwrite it.

`$now` equal to `$based` → nothing to rebase: set `Last checked` to `$now` in the progress
comment and leave `Source` and the commits as they are. Otherwise the source has commits the branch does not,
and the branch is **rebased onto the source**, replaying only its own commits:

```bash
git rebase --onto "origin/$source" "$based" "$branch"
```

A rebase whose conflicts resolve without choosing between the two sides — both sides' changes kept,
as when each added its own entry to the same list — is completed. A conflict that needs a
judgement about which side wins → `git rebase --abort` and **stop**. With `AGTK_ASK_TOOL` set, that
stop is marked `ask` under `With a question tool` in "Every stop" (`references/stopping.md`) and is
asked before the abort, as "An asked stop" there says. After the rebase:

- Every commit id in the progress comment's table has changed. The table lists every commit on
  the branch past the source — a task's, a test fix's (step 7 records each as a row of its own)
  and a `dropped` task's — so map the branch's commits back to the listed ones in order and
  rewrite the `Commits` column, `Source` to `$now` and `Last checked` to `$now`. A count that
  does not match the commits listed → **stop**.
- The branch's own earlier pushes now differ from the local branch, and the remote moves to it
  with `git push --force-with-lease="$branch:$pushed" origin "$branch"` where the branch was
  pushed — only ever to this branch, which this run created and the progress comment names. The
  lease is pinned to the tip read before the rebase: a bare `--force-with-lease` compares against
  the remote-tracking ref the fetch has just moved, and so always matches. Pinned, it refuses when
  the remote holds a commit this run never saw, so somebody else's work is never overwritten.
  A refused push → **stop**. A branch never pushed needs no push here; `open-pr` pushes it.
- A `local` review ledger recorded heads the rebase has rewritten, so the review that follows
  finds it lost and starts its phase at pass 1 over the full diff ("The review ledgers" in
  `references/restart.md`).
