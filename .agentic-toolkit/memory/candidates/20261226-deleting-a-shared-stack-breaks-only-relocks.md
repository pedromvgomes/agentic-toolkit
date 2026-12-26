---
about: "deleting a published stack leaves locked consumers rendering, but every live resolve of a ref without the file fails until they drop the line"
saw:
  - source/toolkit/internal/cli/sync.go
  - source/toolkit/internal/cli/render.go
  - source/toolkit/internal/cli/bumpcheck.go
  - source/toolkit/internal/resolver/resolver.go
---

Observed with a built agtk against a local file:// upstream that deletes a stack.

- `render`, `status`, and `sync` with an unchanged manifest use the locked SHA (`sync.go:64-103`, `render.go` FrozenProvider): exit 0.
- `lock`, `lock --frozen`, `sync` after any manifest edit, on a ref lacking the file: exit 1, `parse stack ... reason: io ... no such file or directory`; lockfile and rendered files untouched.
- `bump check`: exit 1, pin status `error`, `compare with <ref> (<sha>): resolve at candidate ...`.
- `sync --dry-run` does write `lock.yaml` when the lock is stale (`sync.go:69-88` ignores dryRun).
- Once the line is gone, a render clears `hooks` and `_meta.agtk` from settings.json (`adapters/claude/settings.go:69-84`, `:135-152`), leaving `{}` if nothing else was there.
