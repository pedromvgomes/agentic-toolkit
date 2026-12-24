# The lydite verdict

Read this at step 9 when the repository has a `.lydite/` directory.

If the repository has a `.lydite/` directory it uses lydite, and the pull request carries a
comment starting `<!-- lydite:results -->`. The head's checks and statuses decide the verdict;
the comment is detail. It names no head and is rewritten on each push, so the command reports
its rows beside an action-needed verdict or a clean one with a referral pending, and marks them
`possibly_stale` when it saw lydite still running on the head after the comment was written.

Its heading is the verdict and each section (`test`, `scan`, `referral`, …) carries its own
row per check:

- **✅ / all green** → done.
- **🟡 referral** → acceptable. A referral asks a human to clear the change and is not
  something to fix. List every referred row in the report, and say the human clears it by
  commenting `/lydite clear`. A referral row that names something this branch's own diff
  introduced (a `#nosec`, a dropped test) gets one look first: if it is not justified, remove
  it; if it is, leave it and report it. Unattended, a referral is not a stop: the item stays
  `agtk:in-review`, since a pull request in review waits for a person already, and the closing
  comment lists every referred row with `/lydite clear`.
- **❌ failure / red** → not done, even when the repository does not make lydite a required
  check. Fix every finding it lists, as `references/pr-wait.md` says for exit 8.

While the verdict is 🟡, lydite's `lydite/referral` status stays `pending` until a human
clears it. That pending status is expected: it is not a check still running, and the wait does
not hold on it.

`lydite scan --diff-base auto` reproduces the scan locally when a finding needs iterating on
before a push.
