# Warming the base's pins

A review reads each remote stack's review notes at the pins of the lockfile its **rules base**
commits, or its **origin base** when the change is not stacked, from this machine's source cache, and never fetches (ADR 0050). A session that ran
`agtk sync` or `agtk fetch` on the branch holds the branch's pins, not the base's, so a branch
that changed a pin stops its own review with "this machine's source cache lacks it". Warming
caches the base's pins before the review runs, so it never reaches that stop.

It reads only the lockfile that commit holds, so the pins cached are the base's: a branch cannot
choose which commit of a stack its review reads. It writes source content into the cache and
nothing else, and never runs the branch's code.

## Choose the base ref and head

The commit to warm from is the merge base of the base ref and the head under review. The base ref
is the first row that applies:

| Target | Base ref | Head |
| --- | --- | --- |
| PR, stacked: `landing` is set and differs from `base` | `origin/<landing>` | `head` |
| PR, otherwise | `origin/<base>` | `head` |
| local, `--rules-base` given | that ref | `--head`, or `HEAD` |
| local, `--origin-base` given | that ref | `--head`, or `HEAD` |
| local, `--base` given | that ref | `--head`, or `HEAD` |
| local, none of these | the first of `origin/HEAD`, `origin/main`, `origin/master`, `main`, `master` that exists | `HEAD` |

For a PR, read all three over REST, which answers where GraphQL is refused. `landing` is the branch
the pull request's stack lands on, and is null outside a stack:

```sh
gh api 'repos/{owner}/{repo}/pulls/<N>' --jq '{base: .base.ref, head: .head.sha, landing: .stack.base.ref}'
```

## Warm from a checkout of the base

Shell variables do not survive between Bash calls, so the block below runs as one Bash call with
`pr`, `<base ref>` and `<head>` filled in: `pr` is the pull request number, or empty for a local
target. Written in separate calls, `$base` and `$tmp` are empty and the worktree is added from
nothing.

A ref name may contain a single quote, which `git check-ref-format` allows, so a value filled in
verbatim closes its quotes early. Before filling in `<base ref>` and `<head>`, replace every `'` in
each value with `'\''`, so each stays one literal argument between single quotes. `pr` is
unquoted in the block: fill it in only with the decimal pull request number, or leave it empty.

```bash
pr=<N, or leave empty for a local target>
if [ -n "$pr" ]; then
  git fetch origin || exit 1
  git fetch origin "pull/$pr/head" || exit 1
else
  git fetch origin || echo 'git fetch origin failed: warming from local refs' >&2
fi
base=$(git merge-base '<base ref>' '<head>') || exit 1
[ -n "$base" ] || exit 1
git cat-file -e "$base:.agentic-toolkit/lock.yaml" || { echo 'base commits no lockfile: nothing to warm'; exit 0; }
tmp=$(mktemp -d)
git worktree add --detach "$tmp/base" "$base" || { rm -rf "$tmp"; exit 1; }
(cd "$tmp/base" && agtk fetch); rc=$?
git worktree remove --force "$tmp/base"
rm -rf "$tmp"
exit "$rc"
```

The fetches are fatal for a PR because the PR review fetches the pull ref and anchors to the
API-reported base SHA: a stale `origin/<baseRefName>` would warm a different lockfile than the
review reads. The pull ref is fetched by number because the head may be on a fork. A local review
resolves its base from local refs and never fetches, so warming and the review read the same refs
whether or not `git fetch origin` succeeds, and an offline machine or a repo with no `origin`
remote can still run one. For a local target, `git merge-base` and `[ -n "$base" ] || exit 1`
decide whether the base can be found.

The outcomes:

- Exit 0 with `base commits no lockfile: nothing to warm`: the base has no pins of its own to
  cache. The review reads this machine's lockfile instead, which `agtk sync` on the branch already
  serves. Skip warming and review.
- Exit 0 after `agtk fetch`: the base's pins are cached. Review.
- Non-zero: a git step failed (the fetch for a PR, `git merge-base`, `git worktree add`) or
  `agtk fetch` did. Report the stderr of whichever step failed and **stop**. The review would fail
  on the same missing pin or ref, after spending more to get there.

`agtk fetch` caches every (URL, SHA) the base's lockfile pins and the cache lacks. It resolves
no ref and reads no other lockfile.

The worktree is removed whatever `agtk fetch` did: a worktree left behind is listed by every later
`git worktree list` and holds its directory until someone prunes it. `rc` carries the exit code
past the cleanup; `status` is a read-only special parameter in zsh.

Warm again before a later review whose origin or rules base moved, as it does when the base is merged into
the branch.
