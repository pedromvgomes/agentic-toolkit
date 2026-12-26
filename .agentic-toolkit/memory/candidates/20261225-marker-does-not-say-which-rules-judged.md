---
about: "a review made before a pull request joined a stack still counts after it, though the unmerged branch below wrote its rules"
saw:
  - source/toolkit/internal/reviewrun/marker.go
  - source/toolkit/internal/cli/codereview_pr.go
  - source/toolkit/internal/githubapp/pulls.go
---

`anchorPullRequest` (`cli/codereview_pr.go`) sets a rules base only when GitHub reports a stack
(`PullRequest.StackBaseRef`, `githubapp/pulls.go`), so a pull request based on an unmerged branch but in
no stack is judged by that branch's rules. `ReviewMarker` (`reviewrun/marker.go`) records Head, Since,
Complete and Findings, not the commit the rules were read at. `chooseScope` recomputes
merge-base(landing tip, since), which describes history and not that review, so narrowing, the
already-reviewed answer and approval all accept it. `run --pr N --force --full` reads
the whole change again; without `--force` an unchanged head stops at the already-reviewed answer.
The owner accepted this and tracks it in issue 379.
