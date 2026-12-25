---
name: prwait-fake-must-answer-every-read
kind: gotcha
description: A read added to prwait without a route in the CLI tests' fake GitHub fails every poll, and a test left on the default --poll then sleeps between polls and looks like a hang.
anchors:
  - path: source/toolkit/internal/prwait/prwait.go
    blob: fc76e4be01d0
  - path: source/toolkit/internal/cli/tests/prwait_test.go
    blob: 01a816606ca4
  - path: source/toolkit/internal/cli/prwait.go
    blob: 832318e314ae
confidence: verified
---

`read` makes every read of a poll in turn (the pull request, the viewer, workflow runs, check
runs, statuses, comments, review threads) and returns on the first error
(`source/toolkit/internal/prwait/prwait.go:444-480`).

The fake GitHub in the CLI tests answers any route it does not list with 404
(`prGitHub.handle`, `source/toolkit/internal/cli/tests/prwait_test.go:48-71`). Adding a read to
`prwait` without adding its route there turns every poll of those tests into a failed read.

How that shows up depends on the flags. Tests passing `--poll 1ms` end quickly with the
could-not-read verdict (three failed polls in a row). A test that leaves `--poll` at its default
(`prWaitDefaultPoll`, `source/toolkit/internal/cli/prwait.go:189`) waits the real interval between
polls, and the package runs into the `go test` timeout. That reads as a hang, not as a missing route.
Some tests do rely on the default because a clean pull request ends on the first poll
(`prwait_test.go:81`).
