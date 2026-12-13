---
description: Only lock, sync, the bump command and render's --with may resolve a ref against a remote live or import internal/bump; every other command reads the lockfile.
---

# Resolve refs live only from the files the guard test names

`render`, `plan`, `fetch` and `status` must produce the same result offline as the lockfile froze
it. The one exception is a `--with` stack, which `render` resolves live for that run (ADR 0038),
and only from `render_with.go`. A command that resolves a ref against a remote as it is now, or
imports `internal/bump`, reports content the lockfile never pinned.

## Applies to

Every non-test Go file under `source/toolkit` outside `internal/sourcestore`. Naming
`NewLiveProvider`, `LiveProvider`, `NewLockFirstProvider`, `LockFirstProvider`, `NewProber` or
`Prober`, calling `ProvideLive`, or importing `internal/bump`, is allowed only in
`internal/cli/lock.go`, `sync.go`, `bump.go`, `bumpcheck.go` and `render_with.go`. `render.go`,
`plan.go`, `fetch.go` and `status.go` name none of them.

## Example

Bad: calling `sourcestore.NewProber` from `status.go` to show whether a newer tag exists, or
building the `--with` provider in `render.go`. Move the first into the `bump` command and keep
the second in `render_with.go`; `TestLiveResolution*` in
`source/toolkit/internal/cli/tests/live_resolution_surface_test.go` fails if another file does it.
