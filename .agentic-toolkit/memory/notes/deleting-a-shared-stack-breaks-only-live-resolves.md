---
name: deleting-a-shared-stack-breaks-only-live-resolves
kind: gotcha
description: Deleting a published stack leaves locked consumers rendering; lock and a sync after a manifest edit fail, but bump check can still say proposed when an older eligible commit keeps the stack.
anchors:
  - path: source/toolkit/internal/cli/sync.go
    blob: 7370fbdbc6d9
  - path: source/toolkit/internal/cli/render.go
    blob: 9ad59432bb10
  - path: source/toolkit/internal/cli/lock.go
    blob: d7d7d3f76e71
  - path: source/toolkit/internal/cli/bumpcheck.go
    blob: 6be1f8a6fa3b
  - path: source/toolkit/internal/bump/policy.go
    blob: a363cd9e8d0f
confidence: verified
---

The lock and sync behaviour was observed with a built agtk against a local `file://` upstream that
deletes a stack.

- **Keep working:** `render` (`source/toolkit/internal/cli/render.go:113`), `status`
  (`status.go:106`), and `sync` with an unchanged manifest (`sync.go:78`) read the locked SHA.
- **Fail, exit 1:** `lock` and `lock --frozen` (`source/toolkit/internal/cli/lock.go:65`), and `sync`
  after any manifest edit (`sync.go:94`), on a ref lacking the file: `parse stack ... no such file or
  directory`. The lockfile and rendered files are left untouched.
- **`bump check`** reads the pin as `error` only once a version it compares lacks the stack. `check`
  (`source/toolkit/internal/cli/bumpcheck.go:534-549`) compares `d.Target`, the newest version past
  the cooldown, before `d.Waiting`, and stops at the first that is reached and changed. `decideBranch`
  (`source/toolkit/internal/bump/policy.go:204-221`) sets both when the branch head is younger than
  the cooldown. So an eligible older commit that still has the stack and changes other referenced
  content reads `proposed`, while `agtk lock` resolves the head and exits 1. Read from the code, not
  observed in a run.

So a consumer meets the removal at its next unrelated manifest edit, not when the stack is deleted.
Which commands resolve live is [[only-lock-resolves-refs]].
