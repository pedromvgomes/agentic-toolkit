# The request comment and the approval rescan

The commands behind `SKILL.md` steps 8 and 9. Variables mean what `SKILL.md` binds them to; the
comment's body is REFERENCE.md section 4's.

## Posting or editing the request comment

Find it among the comments the run's own account wrote:

```bash
# with `pages` defined as in references/triage.md
comment_id="$(pages "repos/$repo/issues/$n/comments?" \
  | jq -rs --arg me "$me" '[.[] | select(.user.login == $me
        and (.body | startswith("<!-- agtk:merge-dependabot approval-requested")))]
      | sort_by(.created_at) | first | .id // empty')"
```

The earliest such comment is the request comment, as REFERENCE.md says. An empty `$comment_id` means
none exists, and the comment is posted; otherwise it is edited:

```bash
gh api --method PATCH "repos/$repo/issues/comments/$comment_id" -F body=@"$work/$n.request.md"
```

Write the body to a file and pass it with `-F body=@…`, never inline, so the shell does not
rewrite it.

## The approval rescan

For each open dependabot pull request already carrying the run's own request comment, as
`SKILL.md` section 9 finds them:

- **Approved** — by REFERENCE.md's rule, which says what review counts, whose, how write access is
  confirmed, and which pushes since it keep it → read the checks again; green → post
  `/lydite clear` if `referral_pending`, then merge as `SKILL.md` section 7 says. Not green → the fix loop,
  and a fix pushed now voids the approval as that rule says, so the request is renewed.
- **The head moved without an approval that still holds** → evaluate it again from `SKILL.md` section 5 and
  edit the request comment for the new head.
- **Neither** → **awaiting approval**, as before.
