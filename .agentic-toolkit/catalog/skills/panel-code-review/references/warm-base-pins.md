# Warming the base's pins

A review reads each remote stack's review notes at the pins of the lockfile its **origin base**
commits, from this machine's source cache, and never fetches (ADR 0050). A session that ran
`agtk sync` or `agtk fetch` on the branch holds the branch's pins, not the base's, so a branch
that changed a pin stops its own review with "this machine's source cache lacks it". Warming
caches the base's pins before the review runs, so it never reaches that stop.

It reads only the lockfile the base commits, so the pins cached are the base's: a branch cannot
choose which commit of a stack its review reads. It writes source content into the cache and
nothing else, and never runs the branch's code.

## 1 — Find the commit the review reads

The origin base is the merge base of the base ref and the head under review:

| Target | Base ref | Head |
| --- | --- | --- |
| PR | `origin/<baseRefName>` | `headRefOid` |
| local, `--origin-base` given | that ref | `--head`, or `HEAD` |
| local, `--base` given | that ref | `--head`, or `HEAD` |
| local, neither | the first of `origin/HEAD`, `origin/main`, `origin/master`, `main`, `master` that exists | `HEAD` |

For a PR, read both from `gh pr view <N> --json baseRefName,headRefOid`.

```bash
git fetch origin
git fetch origin "pull/<N>/head"          # PR target only: the head may be on a fork
base=$(git merge-base "<base ref>" "<head>")
```

## 2 — Skip when there is nothing to warm

```bash
git cat-file -e "$base:.agentic-toolkit/lock.yaml"
```

When that fails, the base commits no `.agentic-toolkit/lock.yaml` and has no pins of its own to
cache: the review reads this machine's lockfile instead, which `agtk sync` on the branch already
serves. Skip the rest and review.

## 3 — Fetch from a checkout of the base

```bash
tmp=$(mktemp -d)
git worktree add --detach "$tmp/base" "$base"
(cd "$tmp/base" && agtk fetch); status=$?
git worktree remove --force "$tmp/base"
rm -rf "$tmp"
```

Remove the worktree whatever `agtk fetch` did: a worktree left behind is listed by every later
`git worktree list` and holds its directory until someone prunes it.

`agtk fetch` caches every (URL, SHA) the base's lockfile pins and the cache lacks. It resolves
no ref and reads no other lockfile.

When `status` is not zero, report `agtk fetch`'s stderr and **stop**: the review would fail on
the same missing pin, after spending more to get there.

Warm again before a later review whose origin base moved, as it does when the base is merged into
the branch.
