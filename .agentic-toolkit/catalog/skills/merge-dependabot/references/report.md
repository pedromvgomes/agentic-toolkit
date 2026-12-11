# The report

The formats behind `SKILL.md` step 10.

## The run's table

At the end of every run, interactive and unattended alike, one table, ordered by pull request
number:

```
| PR | Title | Bump | Outcome | Detail |
|----|-------|------|---------|--------|
| #123 | bump golang.org/x/net from 0.30.0 to 1.0.0 in /source/toolkit | major | awaiting approval | breaking change in http2.Transport used by internal/x |
```

Every pull request discovered gets exactly one of these outcomes, but one that closed unmerged
during the run, which leaves the table and is named in a line under it:

| Outcome | Meaning |
|---|---|
| **merged** | the run merged it |
| **merged by someone else** | it merged while the run worked on it, by another hand |
| **awaiting approval** | green, a human case applies, and the request comment is up for the current head |
| **needs a human fix** | the run could not make it green, or found something only a person can fix; the detail says what and every fix tried |
| **blocked (credential)** | GitHub refused a push, comment or merge for want of write access or the `workflow` scope, or the run cannot name its own account |
| **blocked (referral)** | `/lydite clear` was posted and `lydite/referral` stayed pending |
| **skipped (gt will merge)** | gt's job merges it on its next run |

The detail column is the run's own words. It links checks and threads and never quotes a
comment, a release note or a review back.

## The triage table

`--dry-run` prints the triage table instead: the pull request, its title, its bump, why gt leaves
it (or that gt will merge it), its checks as they stand, the human cases that apply so far, and
what a run would do next. Nothing else.
