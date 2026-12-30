---
about: "code-review answers needs git to decide even without --apply, and pr wait reads the same ledger's questions without the lost-ledger check, so the two can disagree"
saw:
  - source/toolkit/internal/cli/codereview_answers.go
  - source/toolkit/internal/cli/codereview_ask.go
  - source/toolkit/internal/cli/prwait.go
  - source/toolkit/internal/reviewloop/ledger.go
  - source/toolkit/internal/reviewloop/state.go
---

- `applyAnswers` calls `Ledger.ApplyAnswer` whether or not `--apply` is set (`codereview_answers.go`);
  only `Save` and the label removal are skipped. `agtk: more` therefore reaches `retryStep`
  (`reviewloop/answers.go`), which reads the branch head and `IsAncestor`.
- What is asked is recomputed by `askingOf` (`codereview_ask.go`) from `Ledger.Summary`, not read
  from `questions`. `state()` runs `Rejected()` and `ending()`, which call git, and `load` runs
  `rewritten`/`stopStands`.
- `loopQuestions` (`cli/prwait.go`) uses `reviewloop.ParseQuestions`: shape check only. A ledger
  whose history was rewritten still yields open questions to `pr wait` while `answers` refuses
  with no ledger. Read from the code, not run.
