---
about: "on a stacked branch the local review measures from the default branch unless --base and --rules-base are passed, and a delta re-review survives a base change"
saw:
  - source/toolkit/internal/cli/codereview_loop_run.go
  - source/toolkit/internal/cli/codereview_pr.go
  - source/toolkit/internal/review/git.go
---

`code-review loop run --local` takes `--base` and `--rules-base` until the ledger holds the phase's
bases (`refuseRecordedBases` in `codereview_loop_run.go`). Without them the first local pass leaves the
base empty, so `DetectBase` picks `origin/HEAD` first (`review/git.go` `baseCandidates`), and a branch
stacked on an unmerged one is reviewed with the parent's commits. Nothing detects the stack locally.

Inferred from code, not run: `chooseScope` (`codereview_pr.go`) accepts a delta when
merge-base(new base, since) equals merge-base(new base, head). After a retarget to main while
the parent is unmerged, followed by a push, both are the parent's fork point, so the delta reads
`since..head` and the parent's commits, now part of the diff, are not read. Issues 379 and 382
cover only the same-head reuse.
