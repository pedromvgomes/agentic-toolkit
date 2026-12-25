---
name: review-is-model-free-reviewrun-is-not
kind: invariant
description: capability.go is the only file in source/toolkit/internal/review that names the driver, and source/toolkit/internal/reviewrun is the only code-review package that invokes a model — so a credential belongs above reviewrun, in the CLI.
anchors:
  - path: source/toolkit/internal/review/*.go
    matches:
      - path: source/toolkit/internal/review/builtin.go
        blob: 0217743d2ded
      - path: source/toolkit/internal/review/capability.go
        blob: 267328a581f5
      - path: source/toolkit/internal/review/change.go
        blob: dab7ddcffb78
      - path: source/toolkit/internal/review/condition.go
        blob: 22557cc37b26
      - path: source/toolkit/internal/review/detect.go
        blob: 4d6e563e2d83
      - path: source/toolkit/internal/review/errors.go
        blob: a39009b993fc
      - path: source/toolkit/internal/review/exclude.go
        blob: 449a1d7261d1
      - path: source/toolkit/internal/review/explain.go
        blob: d49d77785270
      - path: source/toolkit/internal/review/fuzz_test.go
        blob: 2a065f2b84ec
      - path: source/toolkit/internal/review/git.go
        blob: fdd731d68717
      - path: source/toolkit/internal/review/glob.go
        blob: 4ade8fb042ce
      - path: source/toolkit/internal/review/language.go
        blob: 96f327522ba1
      - path: source/toolkit/internal/review/manifest.go
        blob: 2f0b77375bc8
      - path: source/toolkit/internal/review/parse.go
        blob: bd9a34bd8c7c
      - path: source/toolkit/internal/review/pr.go
        blob: 68b78ca3294f
      - path: source/toolkit/internal/review/selection.go
        blob: 2e669338b522
      - path: source/toolkit/internal/review/severity.go
        blob: 54af318571d6
      - path: source/toolkit/internal/review/signal.go
        blob: c1c201c11bdb
      - path: source/toolkit/internal/review/symbols.go
        blob: b59d967e2722
      - path: source/toolkit/internal/review/untracked.go
        blob: 8b0a17e460d1
  - path: source/toolkit/internal/reviewrun/run.go
    blob: 22e9faca5a29
  - path: source/toolkit/internal/cli/codereview.go
    blob: af3ba3a8e03d
  - path: source/toolkit/internal/cli/tests/credential_surface_test.go
    blob: a75921d8a23f
  - path: source/toolkit/internal/cli/tests/deterministic_surface_test.go
    blob: d1a9402b4f4c
confidence: verified
---

`source/toolkit/internal/review/capability.go` is the only file in that package that imports
`agentic-driver` (`:14`, and `:3-9` says why), and it constructs nothing — it type-asserts a
provider's interfaces and calls its argument builders. Manifest parsing, profiling, signal detection
and panel selection are all reachable with no provider CLI and no network, which is what makes
`agtk code-review explain`, `panels` and `signals` free to run on a hook.

**Model-free is not the same as offline**: `explain --pr` is model-free but *not* hook-safe. It reads
the pull request and fetches its head, so it needs the App registration or a token (`GH_TOKEN`,
`GITHUB_TOKEN` or gh's login) and fails without one (`source/toolkit/internal/cli/codereview.go:19-28`).

The quick check is `grep -rl agentic-driver source/toolkit/internal/review`, which must return
exactly `capability.go`. `TestTheDriverIsReachedThroughNamedSeamsOnly`
(`source/toolkit/internal/cli/tests/deterministic_surface_test.go`) enforces it by imports: every
non-test `.go` under `source/toolkit/internal` that names the driver must be in `modelInvokingPackages`
(`curator/`, `reviewrun/`) or the `driverSeams` allowlist (`provider/provider.go`,
`review/capability.go`). It skips `_test.go` files deliberately, so a *test* file in `internal/review`
importing the driver fails the grep and passes the test.

`source/toolkit/internal/reviewrun` is the complementary half, stated in its package doc
(`source/toolkit/internal/reviewrun/run.go:1-12`): the only package in code-review that invokes a
model, and nothing there talks to GitHub. It imports `internal/review` one way, never back.
New GitHub-side behaviour driven by a finished review's findings belongs in
`source/toolkit/internal/reviewpost` or the CLI above it, never inside `reviewrun`.

**Consequence for anything credential-shaped:** a GitHub App credential belongs above `reviewrun`, in
the CLI layer that calls it. `TestTheModelInvokingPackagesCannotReachTheCredential`
(`source/toolkit/internal/cli/tests/credential_surface_test.go:99`) runs `go list -deps` over
`reviewrun`, `curator` and `review` and fails if `internal/githubapp` appears transitively. That list
is hand-typed, so a *new* model-invoking package is uncovered until someone adds it — see
[[credential-guards-are-hand-maintained-lists]].

The glob anchor is there because "the only file in the package" is falsified by a file that does not
exist yet.
