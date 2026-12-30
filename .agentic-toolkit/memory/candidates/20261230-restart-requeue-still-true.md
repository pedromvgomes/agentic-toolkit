---
about: "verify still refuses not-queued before the hash path is reached"
saw:
  - source/toolkit/internal/backlog/verify.go
targets: restart-needs-the-item-requeued
verdict: still-true
---

`verify.go:164-165` returns ReasonNotQueued ahead of ReadIssueTrust (`:168`) and verifyByHash (`:171`).
The SKILL.md line pointers in the note were not re-checked.
