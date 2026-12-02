---
name: only-lock-resolves-refs
kind: invariant
description: Every command except lock and sync's relock uses FrozenProvider, so nothing else can reach the network to resolve a ref.
anchors:
  - path: source/toolkit/internal/cli/*.go
    matches:
      - path: source/toolkit/internal/cli/backlog.go
        blob: 6b07e049aa61
      - path: source/toolkit/internal/cli/cloud.go
        blob: bd8ac178be91
      - path: source/toolkit/internal/cli/codereview.go
        blob: 5cc6de117edf
      - path: source/toolkit/internal/cli/codereview_approve.go
        blob: d3e6f4e32beb
      - path: source/toolkit/internal/cli/codereview_approve_test.go
        blob: 0bd43df9aba2
      - path: source/toolkit/internal/cli/codereview_explain_test.go
        blob: 8c0b8ce13689
      - path: source/toolkit/internal/cli/codereview_init.go
        blob: 60a1aec1335e
      - path: source/toolkit/internal/cli/codereview_init_test.go
        blob: 4b36a7202e2d
      - path: source/toolkit/internal/cli/codereview_initialize.go
        blob: b27674748a1e
      - path: source/toolkit/internal/cli/codereview_json_test.go
        blob: 96483e4bdf63
      - path: source/toolkit/internal/cli/codereview_post.go
        blob: b1dafebcf398
      - path: source/toolkit/internal/cli/codereview_post_test.go
        blob: 9b349d33a2e8
      - path: source/toolkit/internal/cli/codereview_pr.go
        blob: 93d853f30949
      - path: source/toolkit/internal/cli/codereview_pr_test.go
        blob: 2c37c785c95a
      - path: source/toolkit/internal/cli/codereview_run.go
        blob: 4585cd35e5c7
      - path: source/toolkit/internal/cli/codereview_scope_test.go
        blob: 87f57fcdf504
      - path: source/toolkit/internal/cli/codereview_threads_test.go
        blob: a62196c4e28b
      - path: source/toolkit/internal/cli/fetch.go
        blob: 1d58f9a1891e
      - path: source/toolkit/internal/cli/guard.go
        blob: 99f1f9cc1d44
      - path: source/toolkit/internal/cli/init.go
        blob: 7b3a2731d9aa
      - path: source/toolkit/internal/cli/jsonout.go
        blob: befda731fe99
      - path: source/toolkit/internal/cli/lock.go
        blob: 427334df0489
      - path: source/toolkit/internal/cli/memory.go
        blob: ab6ee22918af
      - path: source/toolkit/internal/cli/memory_curate_report_test.go
        blob: 25db19014d13
      - path: source/toolkit/internal/cli/paths.go
        blob: dfa2b0d0dca5
      - path: source/toolkit/internal/cli/paths_test.go
        blob: f1f73e437dd7
      - path: source/toolkit/internal/cli/plan.go
        blob: f14020d3fa4c
      - path: source/toolkit/internal/cli/prwait.go
        blob: 1ef4036a8cb9
      - path: source/toolkit/internal/cli/render.go
        blob: 6ce0c6eec9a2
      - path: source/toolkit/internal/cli/render_error_test.go
        blob: c9d380c11494
      - path: source/toolkit/internal/cli/root.go
        blob: 0a642d934c17
      - path: source/toolkit/internal/cli/status.go
        blob: 69dc2a9cd822
      - path: source/toolkit/internal/cli/sync.go
        blob: 8989196e9133
      - path: source/toolkit/internal/cli/sync_stale_test.go
        blob: 45a9c7cba741
      - path: source/toolkit/internal/cli/update.go
        blob: b2b0526bee75
      - path: source/toolkit/internal/cli/workflow.go
        blob: 4f24e7ca0f85
confidence: verified
---

`LiveProvider` resolves user-supplied refs with `git ls-remote`; `FrozenProvider` serves
strictly from the lockfile and never resolves. Only `lock.go:57` and the relock branch of
`sync.go:72` construct the live one. `fetch.go:42`, `plan.go:54`, `render.go:70`,
`status.go:81`, `sync.go:92` and `workflow.go:99` construct the frozen one, so a CI run that has a lockfile can
hydrate and render without a ref ever being re-resolved — that is what makes the committed
lockfile authoritative rather than advisory.

Picking the wrong provider in a new command does not fail loudly. It quietly turns a
reproducible command into one whose output depends on what a branch points at today.

The anchor is the glob `source/toolkit/internal/cli/*.go`, not the files that construct a provider today:
the claim quantifies over the directory, so what falsifies it is a *new* command file, which
per-file anchors can never notice appearing. See
`docs/adr/0005-glob-anchors-mark-quantified-claims.md`.
