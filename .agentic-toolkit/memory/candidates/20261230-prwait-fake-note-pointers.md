---
about: "prwait's read sequence now ends with the loop's questions; default poll pointer moved"
saw:
  - source/toolkit/internal/prwait/prwait.go
  - source/toolkit/internal/cli/prwait.go
targets: prwait-fake-must-answer-every-read
verdict: still-true
---

`read` is `prwait.go:481-525` and returns on the first error, except `ErrForbidden` on workflow
runs; `Options.Questions` is the last read. `prWaitDefaultPoll` is `cli/prwait.go:196`. The CLI
fake's route table was not re-read.
