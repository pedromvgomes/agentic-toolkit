---
description: Only lock, sync and the bump command may resolve a ref against a remote live or import internal/bump; every other command reads the lockfile.
---

# Resolve refs live only from the files the guard test names

`render`, `plan`, `fetch` and `status` must produce the same result offline as the lockfile froze
it. A command that resolves a ref against a remote as it is now, or imports `internal/bump`,
reports content the lockfile never pinned.

## Applies to

Every non-test Go file under `source/toolkit` outside `internal/sourcestore`. Naming
`NewLiveProvider`, `LiveProvider`, `NewProber` or `Prober`, or importing `internal/bump`, is
allowed only in `internal/cli/lock.go`, `sync.go`, `bump.go` and `bumpcheck.go`.

## Example

Bad: calling `sourcestore.NewProber` from `status.go` to show whether a newer tag exists. Move
that into the `bump` command; `TestLiveResolution*` in
`source/toolkit/internal/cli/tests/live_resolution_surface_test.go` fails if another file does it.
