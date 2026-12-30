---
name: pr-wait-judges-a-failure-only-when-settled
kind: gotcha
description: agtk pr wait holds a failure, waiting thread or open owner question until nothing is running; lydite/referral and the no-checks placeholder are the only pending items that do not count as running.
anchors:
  - path: source/toolkit/internal/prwait/prwait.go
    blob: 7ab30ae1407f
  - path: source/toolkit/internal/prwait/tests/settle_test.go
    blob: 8171a81bb427
  - path: source/toolkit/internal/cli/tests/prwait_test.go
    blob: ac44b9e62c59
confidence: verified
---

`judgement.settled()` (`source/toolkit/internal/prwait/prwait.go:619`, used at `:431`) decides whether
`ActionNeeded` may end the wait: every pending item must be `lydite/referral` or the placeholder for a
head with no checks. A referral waits for a person, so holding a failure behind it would stall a fix on
a human; the placeholder has to stay non-blocking so a waiting thread on a bare head still needs action
on the first poll. `Options.FailFast` skips the check. `Options.WaitForReferral` adds the referral to
`pending` (`:564-568`). An open owner question ends the wait by the same rule, and also needs a head
with checks or two empty polls (`:436`).

`Result.Lydite` on a cap reached comes from `capLydite` (`:381`, set `:417-420`, written `:449`), the
detail of the last good poll that found a failure. Writing it straight onto `res` on every poll leaks a
stale detail into the closed, head-moved and could-not-read verdicts
(`TestAClosedPullRequestCarriesNoLyditeDetailFromAnEarlierPoll`,
`prwait/tests/settle_test.go:136`).

A CLI test that asserts a failure listed beside a pending check needs `--fail-fast`; without it the wait
polls until the cap, which with the default 5 minute poll is a hang, not a failure
(`TestPRWaitTextVerdictListsFailingPendingAndWaitingUnderTheirHeadings`,
`source/toolkit/internal/cli/tests/prwait_test.go:571`). See [[prwait-fake-must-answer-every-read]].
