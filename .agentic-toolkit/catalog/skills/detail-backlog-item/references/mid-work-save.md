# Mid-work save (shape C)

The two steps of `SKILL.md` that only shape C takes: leaving the worktree recoverable before the
item is written (step 2), and the progress comment that makes the save resumable (step 7, C).

## Leave the worktree recoverable

Only shape C. An item must never point at work that only exists in a context about to be
discarded.

```bash
git status --porcelain                  # must print nothing
git fetch origin
git rev-parse --abbrev-ref @{upstream}  # must name the branch's remote; fails when there is none
git rev-list --count @{upstream}..HEAD  # must print 0
```

- Uncommitted or unstaged changes: commit them, or say in the body's **State** exactly why they
  are being left and what they are.
- A branch with no upstream, or with commits the upstream lacks: push it. A branch that exists only
  locally is one machine away from being the only copy, and the session that takes the item may
  run on another machine entirely.

If you cannot reach that state — mid-refactor, nothing committable — **stop and say what is
blocking it**. Do not write an item that points at a dirty or unpushed worktree.

## The progress comment

The item has no Feature and no predecessors, its `Source:` is the branch the work was created
from. The work so far lives on the current branch, pushed, which the body never names. Instead the
save also posts the item's **progress comment** — the one comment this skill writes — so that
`implement-backlog-item` takes the restart path onto that branch rather than starting a new one:

```bash
based="$(git merge-base HEAD "origin/<source>")"
# once the issue exists and its number is known:
branch="feat/backlog-${number}-<a word or two of the goal>"
git branch -m "$branch" && git push -u origin "$branch"
```

The comment is in the shape `implement-backlog-item`'s step 4 defines, beginning with its marker
line: `Branch:` is the renamed `$branch`, `Source` and `Last checked` are `$based`, and the table has
one row per task. A task the branch already carries is `done` with its commits, or `rework` when
it is only partly done; a task with no commits is `pending`. It has **no `Body` line**, so the
first run reconciles the work against the body as it stands. Post it as `implement-backlog-item`
step 5 does, from a file with `-F body=@`. The restart refuses a branch outside
`feat/backlog-<number>-<slug>`, so the save renames and pushes the branch as above, and only then
posts the comment. The branch's old name stays on the remote, deliberately: this skill never
deletes a branch, and a person removes it once the item no longer needs it. A branch that cannot
be renamed and pushed is left out of the comment, and **State** says the work is not resumable by a
session. The item is created with `agtk:needs-human` beside its kind label, so the Factory
does not queue it: with no state label it would read as ready. A person queues it when the work is
to be taken up.
