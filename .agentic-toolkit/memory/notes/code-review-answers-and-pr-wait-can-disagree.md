---
name: code-review-answers-and-pr-wait-can-disagree
kind: gotcha
description: code-review answers needs git even without --apply, while pr wait only shape-checks the same ledger's questions, so a rewritten history can make them disagree.
anchors:
  - path: source/toolkit/internal/cli/codereview_answers.go
    blob: e4b2fa6307e9
  - path: source/toolkit/internal/cli/codereview_ask.go
    blob: 5b0334cc8f24
  - path: source/toolkit/internal/cli/prwait.go
    blob: 818751d5c782
  - path: source/toolkit/internal/reviewloop/question.go
    blob: b2d2f34b8fe6
confidence: verified
---

- `applyAnswers` calls `Ledger.ApplyAnswer` whether or not `--apply` is set; only `Save` and the label
  removal are skipped (`source/toolkit/internal/cli/codereview_answers.go:93-102`, `:145`). An answer
  that retries a step reads the branch head and ancestry
  (`source/toolkit/internal/reviewloop/answers.go:185-191`).
- What is asked is recomputed by `askingOf` (`source/toolkit/internal/cli/codereview_ask.go:375`).
- `loopQuestions` (`source/toolkit/internal/cli/prwait.go:279-292`) uses `reviewloop.ParseQuestions`,
  a shape check only (`source/toolkit/internal/reviewloop/question.go:126-132`). So a ledger whose
  history was rewritten can still yield open questions to `pr wait` while `answers` finds no usable
  ledger. Read from the code, not run.
