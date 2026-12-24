# Clearing and merging: confirmation and refusals

The commands and outcomes behind `SKILL.md` step 7.
Variables mean what `SKILL.md` binds them to.

## The merge command

```bash
gh api "repos/$repo/pulls/$n" --jq '{author: .user.login, sha: .head.sha, state, merged}'
gh api -X PUT "repos/$repo/pulls/$n/merge" -f merge_method=squash -f sha="$sha" --jq .merged   # an allowed method; squash under gt
# only once that call succeeded, and only when $delete_branch is true:
gh api -X DELETE "repos/$repo/git/refs/heads/$branch"
```

- The method is one the rules allow: squash under gt, and otherwise the first of squash, merge,
  rebase that every source allows.
- `$branch` is the pull request's head branch. It is deleted, after the merge only, when `delete_branch` is `true` and kept when it is `false`.
- `sha` makes GitHub refuse the merge if the head moved after the read: the code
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
