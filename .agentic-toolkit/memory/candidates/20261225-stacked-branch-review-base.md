---
about: "on a stacked branch the local review loop measures from the default branch, and a delta re-review survives a base change"
saw:
  - source/toolkit/internal/cli/codereview_loop_run.go
  - source/toolkit/internal/cli/codereview_pr.go
  - source/toolkit/internal/review/git.go
---

`code-review loop run` has no `--base` flag (flags: local, pr, panel, json;
`codereview_loop_run.go:75-78`). The first local pass leaves the base empty (`loopRunTarget`),
so `DetectBase` picks `origin/HEAD` first (`review/git.go` `baseCandidates`). On a branch
stacked on another unmerged branch, the local phase therefore reviews the parent's commits too.

Inferred from code, not run: `chooseScope` (`codereview_pr.go`) accepts a delta when
merge-base(new base, since) equals merge-base(new base, head). After a retarget to main while
the parent is unmerged, followed by a push, both are the parent's fork point, so the delta reads
`since..head` and the parent's commits, now part of the diff, are not read. Issues 379 and 382
cover only the same-head reuse.
