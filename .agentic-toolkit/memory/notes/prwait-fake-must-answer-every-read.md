---
name: prwait-fake-must-answer-every-read
kind: gotcha
description: A read added to prwait without a route in the CLI tests' fake GitHub fails every poll, and a test left on the default --poll then sleeps between polls and looks like a hang.
anchors:
  - path: source/toolkit/internal/prwait/prwait.go
    blob: 7ab30ae1407f
  - path: source/toolkit/internal/cli/tests/prwait_test.go
    blob: ac44b9e62c59
  - path: source/toolkit/internal/cli/prwait.go
    blob: 818751d5c782
confidence: verified
---

`read` makes every read of a poll in turn (the pull request, the viewer, workflow runs, check runs,
statuses, comments, review threads, then the review loop's questions) and returns on the first error,
except `ErrForbidden` on workflow runs (`source/toolkit/internal/prwait/prwait.go:481-525`).

The fake GitHub in the CLI tests answers any route it does not list with 404
(`prGitHub.handle`, `source/toolkit/internal/cli/tests/prwait_test.go:56-84`). Adding a read to
`prwait` without adding its route there turns every poll of those tests into a failed read.

How that shows up depends on the flags. Tests passing `--poll 1ms` end quickly with the
could-not-read verdict after consecutive failed polls (`prwait.go:404`). A test that leaves `--poll` at
its default (`prWaitDefaultPoll`, `source/toolkit/internal/cli/prwait.go:190`) waits the real interval
between polls, and the package runs into the `go test` timeout. That reads as a hang, not as a missing
route. Some tests can rely on the default because a clean pull request ends on the first poll
(`prwait_test.go:94`).
