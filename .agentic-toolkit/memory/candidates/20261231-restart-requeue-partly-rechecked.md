---
about: "verify still refuses not-queued before the --sha256 path; the skill's line pointers were not re-checked"
saw:
  - source/toolkit/internal/backlog/verify.go
targets: restart-needs-the-item-requeued
verdict: unchecked
---

In `backlog/verify.go` the `not-queued` case of `Verify` precedes `ReadIssueTrust` and
`verifyByHash`. `implement-backlog-item/SKILL.md` and `references/restart.md` were not read: the
task (extracting the rules into a library) did not touch them.
