---
name: review-marker-does-not-record-the-rules-base
kind: gotcha
description: "A review made before a pull request joined a GitHub stack still counts afterwards, although the unmerged branch below supplied its rules: the marker does not record which commit the rules were read at."
anchors:
  - path: source/toolkit/internal/reviewrun/marker.go
    blob: 8cfe15777f24
  - path: source/toolkit/internal/cli/codereview_pr.go
    blob: 7939813b0942
  - path: source/toolkit/internal/githubapp/pulls.go
    blob: a5b86135c762
  - path: source/toolkit/internal/reviewapprove/gate.go
    blob: 8220e692e488
confidence: verified
---

`anchorPullRequest` sets a rules base only when GitHub reports a stack landing on another branch than
the pull request's base (`source/toolkit/internal/cli/codereview_pr.go:736-744`; `StackBaseRef`,
`source/toolkit/internal/githubapp/pulls.go:20-22`). A pull request based on an unmerged branch but in
no stack is therefore judged by that branch's rules (`rulesRef`, `codereview_pr.go:154-159`).

`ReviewMarker` records Head, Since, Complete and Findings, and not the rules commit
(`source/toolkit/internal/reviewrun/marker.go:114-126`). After the pull request joins the stack,
three readers accept the earlier review:

- **Narrowing.** `chooseScope` recomputes merge-base(landing tip, since) (`codereview_pr.go:135-140`).
  That describes the branch's history, not the rules the earlier review used.
- **The already-reviewed answer.** `carriesAVerdictFor` looks at the head only
  (`codereview_pr.go:791-794`); see [[suppression-requires-a-complete-verdict]].
- **Approval.** `ReviewChain` walks markers by commit
  (`source/toolkit/internal/reviewapprove/gate.go:179-201`).

To have the whole change judged again by the landing branch's rules, run
`agtk code-review run --pr N --force --full`. `--full` alone stops at the already-reviewed answer on an
unchanged head (`codereview_pr.go:992-996`). The session that found this reported that the owner accepts
the gap and tracks it in issue 379; the issue was not read when this note was written.

The same gap for the diff's base is [[delta-re-review-survives-a-retarget]].
