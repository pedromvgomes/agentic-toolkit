---
about: "answers still needs git without --apply while pr wait only shape-checks; the code moved to reviewpost"
saw:
  - source/toolkit/internal/reviewpost/answer.go
  - source/toolkit/internal/cli/prwait.go
targets: code-review-answers-and-pr-wait-can-disagree
verdict: still-true
---

`DecideAnswers` (`reviewpost/answer.go:162`) calls `Ledger.ApplyAnswer` (`:178`) whether or not
`--apply` is set; `cli/codereview_answers.go:92` skips only the save and label. `AskingOf` is
`reviewpost/asking.go:30`. `loopQuestions` (`cli/prwait.go:283`) uses `ParseQuestions` (`:296`).
