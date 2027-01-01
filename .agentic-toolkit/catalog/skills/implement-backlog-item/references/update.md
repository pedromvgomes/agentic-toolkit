# Bringing the branch up to its source

Read this at step 7 when the source has moved since the work started. In a stacked run, "The move" in
`references/stacked.md` takes its place.

The branch was pushed and the remote holds a commit the local branch lacks → **stop**: somebody
else's work is on it.

`$now` equal to `$based` → nothing to merge: set `Last checked` to `$now` in the progress
comment and leave `Source` and the commits as they are. Otherwise the source has commits the branch does not,
and the source is **merged into the branch**, never rebased onto: a rebase rewrites pushed commits, and
only a force push moves the remote branch after one.

```bash
git merge --no-edit "origin/$source"
```

A merge that applies cleanly, or whose conflicts resolve without choosing between the two sides — both
sides' changes kept, as when each added its own entry to the same list — is committed as an ordinary
merge commit. A conflict that needs a judgement about which side wins → `git merge --abort` and
**stop**. With `AGTK_ASK_TOOL` set, that stop is marked `ask` under `With a question tool` in "Every
stop" (`references/stopping.md`) and is asked before the abort, as "An asked stop" there says. After
the merge:

- Set `Source` and `Last checked` to `$now` in the progress comment. The `Commits` column stands: every
  listed commit keeps its id, and the merge commit takes no row.
- Where the branch was pushed, push it with a plain `git push -u origin "$branch"`. A refused push →
  **stop**. A branch never pushed needs no push here; `open-pr` pushes it.
