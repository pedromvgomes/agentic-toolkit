---
about: "agtk bump check can report a pin as proposed, exit 11, although the stack is already gone at the newest version"
targets: deleting-a-shared-stack-breaks-only-live-resolves
verdict: now-false
saw:
  - source/toolkit/internal/cli/bumpcheck.go
  - source/toolkit/internal/bump/policy.go
---

`check` (`cli/bumpcheck.go`) compares `d.Target`, the newest version past the cooldown, before
`d.Waiting`, the newest one still inside it, and stops at the first that is reached and changed.
`decideBranch` (`bump/policy.go`) sets both when the branch head is younger than the cooldown. So when
an eligible older commit still has the stack and changes other referenced content, the comparison with
the head that lacks the stack never runs: the pin reads `proposed`, while `agtk lock` resolves the head
and exits 1. The pin reads `error` once a version compared lacks the stack. This narrows the note
`deleting-a-shared-stack-breaks-only-live-resolves`, which says bump check exits 1 whenever the stack
is gone. Read from the code, not observed in a run.
