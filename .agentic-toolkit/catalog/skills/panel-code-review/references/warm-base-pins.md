# Warming the base's pins

A review reads each remote stack's review notes at the pins of the lockfile its **origin base**
commits, from this machine's source cache, and never fetches (ADR 0050). A session that ran
`agtk sync` or `agtk fetch` on the branch holds the branch's pins, not the base's, so a branch
that changed a pin stops its own review with "this machine's source cache lacks it". Warming
caches the base's pins before the review runs, so it never reaches that stop.

It reads only the lockfile the base commits, so the pins cached are the base's: a branch cannot
choose which commit of a stack its review reads. It writes source content into the cache and
nothing else, and never runs the branch's code.

## Choose the base ref and head

The origin base is the merge base of the base ref and the head under review:

| Target | Base ref | Head |
| --- | --- | --- |
| PR | `origin/<baseRefName>` | `headRefOid` |
| local, `--origin-base` given | that ref | `--head`, or `HEAD` |
| local, `--base` given | that ref | `--head`, or `HEAD` |
| local, neither | the first of `origin/HEAD`, `origin/main`, `origin/master`, `main`, `master` that exists | `HEAD` |

For a PR, read both from `gh pr view <N> --json baseRefName,headRefOid`.

## Warm from a checkout of the base

Shell variables do not survive between Bash calls, so the block below runs as one Bash call with
`<base ref>` and `<head>` filled in. Written in separate calls, `$base` and `$tmp` are empty and
the worktree is added from nothing. Drop the `pull/<N>/head` fetch unless the target is a PR: the
head may be on a fork.

```bash
git fetch origin || exit 1
git fetch origin "pull/<N>/head" || exit 1
base=$(git merge-base "<base ref>" "<head>") || exit 1
[ -n "$base" ] || exit 1
git cat-file -e "$base:.agentic-toolkit/lock.yaml" || { echo 'base commits no lockfile: nothing to warm'; exit 0; }
tmp=$(mktemp -d)
git worktree add --detach "$tmp/base" "$base" || { rm -rf "$tmp"; exit 1; }
(cd "$tmp/base" && agtk fetch); rc=$?
git worktree remove --force "$tmp/base"
rm -rf "$tmp"
exit "$rc"
```

The outcomes:

- Exit 0 with `base commits no lockfile: nothing to warm`: the base has no pins of its own to
  cache. The review reads this machine's lockfile instead, which `agtk sync` on the branch already
  serves. Skip warming and review.
- Exit 0 after `agtk fetch`: the base's pins are cached. Review.
- Non-zero: report `agtk fetch`'s stderr and **stop**. The review would fail on the same missing
  pin, after spending more to get there.

`agtk fetch` caches every (URL, SHA) the base's lockfile pins and the cache lacks. It resolves
no ref and reads no other lockfile.

The worktree is removed whatever `agtk fetch` did: a worktree left behind is listed by every later
`git worktree list` and holds its directory until someone prunes it. `rc` carries the exit code
past the cleanup; `status` is a read-only special parameter in zsh.

Warm again before a later review whose origin base moved, as it does when the base is merged into
the branch.
