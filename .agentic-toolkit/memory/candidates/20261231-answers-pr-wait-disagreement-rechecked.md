---
about: "answers still needs git without --apply while pr wait only shape-checks; the code is in the library"
saw:
  - source/agentic-toolkit/reviewanswers/asking.go
  - source/toolkit/internal/reviewpost/answer.go
  - source/agentic-toolkit/prwait/questions.go
targets: code-review-answers-and-pr-wait-can-disagree
verdict: still-true
---

`DecideAnswers` (`reviewpost/answer.go:25`) calls `Ledger.ApplyAnswer` (`:34`) whether or not
`--apply` is set; `cli/codereview_answers.go` skips only the save and label. `AskingOf` is
`reviewanswers/asking.go:30`. `LoopQuestions` (`prwait/questions.go:21`) uses `ParseQuestions` (`:34`).
