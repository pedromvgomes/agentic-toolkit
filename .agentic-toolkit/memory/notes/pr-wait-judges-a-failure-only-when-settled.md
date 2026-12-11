---
name: pr-wait-judges-a-failure-only-when-settled
kind: gotcha
description: agtk pr wait holds a failure or waiting thread until nothing is running; lydite/referral and the no-checks placeholder are the only pending items that do not count as running.
anchors:
  - path: source/toolkit/internal/prwait/prwait.go
    blob: fc76e4be01d0
  - path: source/toolkit/internal/prwait/tests/settle_test.go
    blob: 8171a81bb427
  - path: source/toolkit/internal/cli/tests/prwait_test.go
    blob: 01a816606ca4
confidence: verified
---

`judgement.settled()` (used at `prwait/prwait.go:399`) decides whether `ActionNeeded` may end the wait: every pending
item must be `lydite/referral` or the placeholder for a head with no checks. A referral waits for a person, so holding
a failure behind it would stall a fix on a human; the placeholder has to stay non-blocking so a waiting thread on a bare
head still needs action on the first poll. `Options.FailFast` skips the check (`:399`). `Options.WaitForReferral` adds
the referral to `pending` without making it count as running.

`Result.Lydite` on a cap reached comes from `capLydite` (`:349`, set `:385-387`), the detail of the last good poll that
found a failure. Writing it straight onto `res` on every poll leaks a stale detail into the closed, head-moved and
could-not-read verdicts, because the CLI prints it whenever it is non-nil
(`TestAClosedPullRequestCarriesNoLyditeDetailFromAnEarlierPoll`).

A CLI test that asserts a failure listed beside a pending check needs `--fail-fast`; without it the wait polls until the
cap, which with the default 5 minute poll is a hang, not a failure
(`TestPRWaitTextVerdictListsFailingPendingAndWaitingUnderTheirHeadings`). See [[prwait-fake-must-answer-every-read]].
