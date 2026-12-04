# Clearing and merging: confirmation and refusals

The commands and outcomes behind `SKILL.md` step 7.
Variables mean what `SKILL.md` binds them to.

## The merge command

```bash
gh api "repos/$repo/pulls/$n" --jq '{author: .user.login, sha: .head.sha, state, merged}'
args=(--squash --match-head-commit "$sha")               # an allowed method; squash under gt
[ "$delete_branch" = true ] && args+=(--delete-branch)
gh pr merge "$n" --repo "$repo" "${args[@]}"
```

- The method is one the rules allow: squash under gt, and otherwise the first of squash, merge,
  rebase that every source allows.
- The branch is deleted when `delete_branch` is `true` and kept when it is `false`.
- `--match-head-commit` makes GitHub refuse the merge if the head moved after the read: the code
  merged is the code evaluated.

## Confirming the clear

Confirm it took, re-reading the head's statuses once a minute for up to ten minutes, as a
background command:

```bash
gh api "repos/$repo/commits/$sha/statuses" \
  --jq '[.[] | select(.context == "lydite/referral")][0].state'
```

Still `pending` after that → **blocked (referral)**, and the pull request is not merged.

## A refused merge

A refused merge is read for its reason: wanting a review → **awaiting approval**; the referral
still pending → **blocked (referral)**; the branch behind → merge the base in and wait again;
write access or the `workflow` scope → **blocked (credential)**; already merged →
**merged by someone else**. Anything else → **needs a human fix**, with GitHub's refusal.
