---
name: merge-severity-is-order-independent
kind: invariant
description: A judge merge settles an unverified survivor's severity from every merge so far, not the latest, so the result must not depend on the order the judge lists merges in.
anchors:
  - path: source/toolkit/internal/reviewrun/finding.go
    blob: f810e1535646
  - path: source/toolkit/internal/reviewrun/pipeline_test.go
    blob: 4ef28bd4d234
confidence: verified
---

`Finding.absorb` (`reviewrun/finding.go:383`) lends a merged finding's severity to the survivor only where the judge
could not have set it. A survivor that is not unverified takes only a more serious severity from an unverified merged
finding (`:389-394`); every other merge keeps the severity the judge gave it. A survivor that started unverified records
a `doubt` (`:385-387`): the floor `at` (most serious of its own and its unverified merges, ties broken by the more
serious filed severity, `:396-405`) and the most serious confirmed merge `confirm` (picked by `outranks`, `:432`). The
survivor takes the confirmation only when it is at least as serious as the floor (`:413-419`); a milder one leaves it
unverified with its own verdict. Because both are recomputed from the stored `doubt` rather than the latest merge, the
same set of merges gives the same survivor in any order; a naive "last merge wins" would not.
Related: [[unverified-is-lowered-by-agtk-not-the-validator]].
