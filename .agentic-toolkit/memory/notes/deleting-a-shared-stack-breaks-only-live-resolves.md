---
name: deleting-a-shared-stack-breaks-only-live-resolves
kind: gotcha
description: Deleting a published stack leaves locked consumers rendering, but lock, bump check and any sync after a manifest edit fail on a ref without the file until the consumer drops the line.
anchors:
  - path: source/toolkit/internal/cli/sync.go
    blob: 39d4c91b424e
  - path: source/toolkit/internal/cli/render.go
    blob: ead4588ee0e5
  - path: source/toolkit/internal/cli/lock.go
    blob: 5b9445394789
  - path: source/toolkit/internal/cli/bumpcheck.go
    blob: 8dc0eb29c9eb
confidence: verified
---

Observed with a built agtk against a local `file://` upstream that deletes a stack; the code paths
agree.

- **Keep working:** `render` (`source/toolkit/internal/cli/render.go:105`), `status`, and `sync` with
  an unchanged manifest (`source/toolkit/internal/cli/sync.go:64`, `:95`) read the locked SHA.
- **Fail, exit 1:** `lock` and `lock --frozen` (`source/toolkit/internal/cli/lock.go:64`), and `sync`
  after any manifest edit (`sync.go:69-74`), on a ref lacking the file: `parse stack ... no such file
  or directory`. The lockfile and rendered files are left untouched.
- **`bump check`** exits 1 with the pin's status `error`
  (`source/toolkit/internal/cli/bumpcheck.go:534`).

So a consumer meets the removal at its next unrelated manifest edit, not when the stack is deleted.
Which commands resolve live is [[only-lock-resolves-refs]].
