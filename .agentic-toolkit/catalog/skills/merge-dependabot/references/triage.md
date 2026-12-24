# Triage: discovering, reading the policy, classifying and skipping

The commands and rules behind `SKILL.md` steps 1 to 4, read before step 1 runs. Variables mean
what `SKILL.md` binds them to.

## Discovering

Open, non-draft pull requests authored by `dependabot[bot]`, from this repository, over REST:

```bash
set -o pipefail; pages() { local p b; for p in $(seq 40); do b="$(gh api "${1}per_page=100&page=$p")" || return 1; jq -c '.[]' <<<"$b"; [ "$(jq length <<<"$b")" -eq 100 ] || return 0; done; return 1; }
pages "repos/$repo/pulls?state=open&" \
  | jq -r 'select(.user.login == "dependabot[bot]" and .draft == false
                     and .head.repo.full_name == .base.repo.full_name)
            | [.number, .head.sha, .head.ref, .base.ref, .title] | @tsv' >"$work/prs.tsv"
```

`pages` reads a list to its end; it is defined again, `pipefail` included, in each Bash call that
uses it, here and in the files below. A read that fails is never an empty list. For each pull request, read what it touches:

```bash
pages "repos/$repo/pulls/$n/files?" | jq -r .filename >"$work/$n.files"
grep -q '^\.github/workflows/' "$work/$n.files" && touches_workflows=1
```

## Reading the policy

**The live rules of the base branch.** The effective rules of every active ruleset on the branch
are readable with plain read access:

```bash
gh api "repos/$repo/rules/branches/$base" >"$work/rules-$base.json"
jq '.[] | select(.type == "pull_request") | .parameters
       | {allowed_merge_methods, required_approving_review_count,
          require_code_owner_review, require_last_push_approval}' "$work/rules-$base.json"
jq '.[] | select(.type == "required_status_checks") | .parameters.strict_required_status_checks_policy' \
  "$work/rules-$base.json"
```

Classic branch protection, where the branch has it, adds to that:

```bash
gh api "repos/$repo/branches/$base/protection" \
  --jq '{reviews: .required_pull_request_reviews, strict: .required_status_checks.strict}'
gh api "repos/$repo" --jq '{allow_squash_merge, allow_merge_commit, allow_rebase_merge}'
```

A 404 from the protection read means the branch has none. A refusal means this credential cannot
see it; then each pull request's `reviewDecision`
(`gh pr view "$n" --repo "$repo" --json reviewDecision`) reading `REVIEW_REQUIRED` is the sign
that a review is required, and is read as such. Only GraphQL answers that field: where it is
refused, the decision is unknown and is read as a review being required, never as approved.

**The `dependabot_auto_merge:` block of `.gt-repo.yaml`** on the base branch:

```bash
gh api "repos/$repo/contents/.gt-repo.yaml?ref=$base" --jq .content | base64 -d >"$work/gt-repo.yaml"
```

A key the block does not set takes gt's default — `max_bump: minor`, `github_app: false`,
`delete_branch: true` — and so does every key when the block is absent. A key set to `false` is
`false`: read it with a parser that tells an absent key from a false one, never with an
alternative operator such as jq's or yq's `//`, which treats an explicit `false` as missing and
turns `delete_branch: false` back into `true`. The same block's `enabled: false` means gt's job
merges nothing, so the skip rule below skips nothing.

**Outside gt** — no `.gt-repo.yaml` on the base branch — the same rules apply with the live rules
as the only source: the three keys take gt's defaults, and since no job merges anything, nothing
is skipped as gt's.

## Classifying the bump

The versions are read from the title with gt's pattern:

```
from <op>? *v?(\d+)(\.(\d+))?(\.(\d+))?(-[A-Za-z0-9.-]+)? to <op>? *v?(\d+)(\.(\d+))?(\.(\d+))?(-[A-Za-z0-9.-]+)?
<op> is one of  >=  <=  ==  !=  ~>  =  <  >  ~  ^
```

- The majors differ → **major**. Otherwise the minors differ → **minor**. Otherwise **patch**.
- An omitted component counts as zero, so `from 4 to 5` is major and `from 4 to 4.1` is minor.
- A compound range (`from >=1.0,<2.0`) does not match, by design: its two halves reduce to no
  single pair.

**A grouped pull request** ("bump the … group …") carries no pair in its title. It takes the
largest bump among the updates its body lists, each read from a line of the form
``Updates `<package>` from <old> to <new>`` with the same version pattern. A group whose body
yields no pair is treated as an unparseable title.

## The skip rule

```bash
gh api "repos/$repo/pulls/$n" --jq '{mergeable, mergeable_state}'
```

GitHub computes mergeability lazily, so an `unknown` state on the first read is re-read a few times, a
few seconds apart, before it is believed. A pull request still `unknown` after that is skipped
(gt will merge): gt's job treats it the same way and the next run reads it settled.

Every other pull request is the run's. gt leaves one open for one of four reasons, and they are
the kinds this skill handles:

- **a bump above `max_bump`**;
- **failing checks**, which includes a branch that is behind its base or in conflict with it;
- **a GitHub Actions workflow file** it may not merge, when `github_app` is `false`;
- **held only by `lydite/referral`**: everything green, and the one required status pending is
  lydite's referral, which gt's job cannot clear.
