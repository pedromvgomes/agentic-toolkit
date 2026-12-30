---
name: merge-severity-is-order-independent
kind: invariant
description: A judge merge settles an unverified survivor's severity from every merge so far, not the latest, so the result must not depend on the order the judge lists merges in.
anchors:
  - path: source/toolkit/internal/reviewrun/finding.go
    blob: 42bc5e815152
  - path: source/toolkit/internal/reviewrun/pipeline_test.go
    blob: adac112df24a
confidence: verified
---

`Finding.absorb` (`reviewrun/finding.go:387`) lends a merged finding's severity to the survivor only where the judge
could not have set it. A survivor that is not unverified takes only a more serious severity from an unverified merged
finding (`:393-398`); every other merge keeps the severity the judge gave it. A survivor that started unverified records
a `doubt` (`:389-391`): the floor `at` (most serious of its own and its unverified merges, ties broken by the more
serious filed severity, `:400-409`) and the most serious confirmed merge `confirm` (picked by `outranks`, `:436`). The
survivor takes the confirmation only when it is at least as serious as the floor (`:417-423`); a milder one leaves it
unverified with its own verdict. Because both are recomputed from the stored `doubt` rather than the latest merge, the
same set of merges gives the same survivor in any order; a naive "last merge wins" would not.
Related: [[unverified-is-lowered-by-agtk-not-the-validator]].
