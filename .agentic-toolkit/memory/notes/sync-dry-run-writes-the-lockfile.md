---
name: sync-dry-run-writes-the-lockfile
kind: gotcha
description: agtk sync --dry-run still re-locks against the network and writes lock.yaml when the lock is stale; dry-run covers only the render.
anchors:
  - path: source/toolkit/internal/cli/sync.go
    blob: 39d4c91b424e
confidence: verified
---

`runSync` never consults `dryRun` in its stale-lock branch: it resolves live and calls
`writeLockfile` (`source/toolkit/internal/cli/sync.go:69-89`). The flag reaches only
`renderPlatforms` (`:105`). The lock is stale when it is missing, records no manifest digest, or its
digest differs from the manifest's (`:120-137`), so previewing a manifest edit with `sync --dry-run`
moves the pins.
