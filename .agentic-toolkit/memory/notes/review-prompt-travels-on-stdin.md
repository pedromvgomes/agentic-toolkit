---
name: review-prompt-travels-on-stdin
kind: gotcha
description: The review prompt reaches the provider on stdin, not argv, only because agentic-driver is at v0.10.0 or later; older versions fail on Linux with E2BIG for large diffs, and tests must read Fake.Stdin.
anchors:
  - path: source/toolkit/go.mod
    blob: 939bbbdcb064
  - path: source/toolkit/internal/reviewrun/invoke.go
    blob: 91cffca57c99
  - path: source/toolkit/internal/curator/tests/codex_test.go
    blob: 686ea1793de3
  - path: source/toolkit/internal/curator/tests/run_test.go
    blob: 9b379320543d
confidence: suspect
---

Linux caps a single argv element at 128 KiB, so a prompt embedding a whole diff fails at exec
with "argument list too long"; macOS only limits the aggregate, so the same request passes there.
`go.pedromvgomes.dev/agentic-driver` is pinned at v0.11.0 (`source/toolkit/go.mod:16`). agtk only sets
`agentic.Request.Prompt` (`request`, `reviewrun/invoke.go:130`); argv/stdin assembly lives entirely in
the driver, so `go.mod`'s version line is the only guard against downgrading.

Testing: prompt text does not appear in argv, so assert on `fake.Stdin(t)`, not
`fake.Recorded(t).Args` (as `curator/tests/codex_test.go:111` and `run_test.go:220` do); flag
assertions stay on argv.

Suspect: the driver-internal claims (that v0.10.0 introduced the split) were read from the module
cache in an earlier session and were not re-checked here; the pin and the tests were.
