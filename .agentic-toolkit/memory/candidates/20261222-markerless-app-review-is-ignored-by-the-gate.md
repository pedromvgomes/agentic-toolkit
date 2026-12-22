---
about: "a COMMENT review with no review marker posts through code-review post and the relay unchanged, and the gate skips it; a thread carrying a finding marker then suppresses that finding from later review markers"
saw:
  - source/toolkit/internal/cli/codereview_post.go
  - source/toolkit/internal/reviewapprove/gate.go
  - source/toolkit/internal/reviewrun/thread.go
  - source/toolkit/internal/reviewpost/body.go
---

`relayedReview.check` (`codereview_post.go`) checks commit_id, event COMMENT and file-comment binding,
not the body. `LastReview` and `LastCompleteReview` (`gate.go:119,145`) `continue` past a body with no
parseable marker, so it neither counts nor supersedes. `ParseReviewMarker` reads raw text, and
evidence is written byte for byte (`reviewpost/body.go:508`), so text composed for such a post must be
neutralised or a marker quoted in it is the only marker and is believed.
`Threads.suppress` (`reviewrun/thread.go:229`) drops a finding with an open or resolved fingerprinted
thread, so a hand-posted finding thread is in no review marker: only `unresolved` in gate.go holds
approval on it, and resolving it with no answer clears it (inferred from reading, no test run).
