---
name: only-lock-resolves-refs
kind: invariant
description: Only lock, sync's relock, render --with and bump check resolve a ref live; every other command that resolves a plan uses a lockfile-only provider, so it never re-resolves a ref.
anchors:
  - path: source/toolkit/internal/cli/*.go
    matches:
      - path: source/toolkit/internal/cli/app.go
        blob: 3ec3773901b9
      - path: source/toolkit/internal/cli/backlog.go
        blob: 3f56a52256a8
      - path: source/toolkit/internal/cli/backlog_errors_test.go
        blob: ca8325c2d1bb
      - path: source/toolkit/internal/cli/backlog_state.go
        blob: c0a3709b7213
      - path: source/toolkit/internal/cli/backlog_state_test.go
        blob: 9e78324fa637
      - path: source/toolkit/internal/cli/bump.go
        blob: 8fa4f7d48086
      - path: source/toolkit/internal/cli/bumpcheck.go
        blob: 8dc0eb29c9eb
      - path: source/toolkit/internal/cli/bumpcheck_catalog_internal_test.go
        blob: 6f6874ab83fe
      - path: source/toolkit/internal/cli/bumpcheck_concurrency_test.go
        blob: ce864c3cbbb4
      - path: source/toolkit/internal/cli/cloud.go
        blob: 12b45c4d326f
      - path: source/toolkit/internal/cli/codereview.go
        blob: af3ba3a8e03d
      - path: source/toolkit/internal/cli/codereview_accept.go
        blob: 123f87407f80
      - path: source/toolkit/internal/cli/codereview_approve.go
        blob: 92071d4c2bbc
      - path: source/toolkit/internal/cli/codereview_approve_test.go
        blob: f21fb54c763a
      - path: source/toolkit/internal/cli/codereview_explain_test.go
        blob: 9bcc4c557d7b
      - path: source/toolkit/internal/cli/codereview_init.go
        blob: a5547f5df0cd
      - path: source/toolkit/internal/cli/codereview_init_test.go
        blob: 644a57fe6dbe
      - path: source/toolkit/internal/cli/codereview_initialize.go
        blob: 324e51120083
      - path: source/toolkit/internal/cli/codereview_json_test.go
        blob: 8ad6232b4898
      - path: source/toolkit/internal/cli/codereview_loop.go
        blob: 65f5edcc21d4
      - path: source/toolkit/internal/cli/codereview_loop_run.go
        blob: 2956c3fcb756
      - path: source/toolkit/internal/cli/codereview_loop_run_errors_test.go
        blob: f29c183c71f8
      - path: source/toolkit/internal/cli/codereview_loop_run_lock_unix_test.go
        blob: 25b9ce9b2b8a
      - path: source/toolkit/internal/cli/codereview_loop_run_test.go
        blob: a584b9cde53b
      - path: source/toolkit/internal/cli/codereview_post.go
        blob: 0a3574123d9e
      - path: source/toolkit/internal/cli/codereview_post_test.go
        blob: cd0419e2c774
      - path: source/toolkit/internal/cli/codereview_pr.go
        blob: 724183b20e4b
      - path: source/toolkit/internal/cli/codereview_pr_test.go
        blob: a4944cd0052e
      - path: source/toolkit/internal/cli/codereview_result.go
        blob: f9e096649073
      - path: source/toolkit/internal/cli/codereview_result_test.go
        blob: c0d1259f5a8e
      - path: source/toolkit/internal/cli/codereview_run.go
        blob: 21a84e3e9846
      - path: source/toolkit/internal/cli/codereview_run_errors_test.go
        blob: ccde1107ece9
      - path: source/toolkit/internal/cli/codereview_scope_test.go
        blob: 87f57fcdf504
      - path: source/toolkit/internal/cli/codereview_stacknotes.go
        blob: b453a5d1923f
      - path: source/toolkit/internal/cli/codereview_stacknotes_lockfile_test.go
        blob: bc1cc99924e2
      - path: source/toolkit/internal/cli/codereview_stacknotes_test.go
        blob: 23004b0202b2
      - path: source/toolkit/internal/cli/codereview_threads_test.go
        blob: 6c7f3f6b55d3
      - path: source/toolkit/internal/cli/codereview_triage.go
        blob: b273d62f5c9c
      - path: source/toolkit/internal/cli/fetch.go
        blob: ee213ec6a0f4
      - path: source/toolkit/internal/cli/guard.go
        blob: 896b7665810c
      - path: source/toolkit/internal/cli/home_test.go
        blob: 3a5ec85fabd9
      - path: source/toolkit/internal/cli/init.go
        blob: b56b1fc4296f
      - path: source/toolkit/internal/cli/init_scaffold_test.go
        blob: 5448b5f56b35
      - path: source/toolkit/internal/cli/jsonout.go
        blob: 1a7d0eacc162
      - path: source/toolkit/internal/cli/lock.go
        blob: 5b9445394789
      - path: source/toolkit/internal/cli/manifestflags.go
        blob: 104ea17fee57
      - path: source/toolkit/internal/cli/memory.go
        blob: 3f9810d193c3
      - path: source/toolkit/internal/cli/memory_curate_report_test.go
        blob: 25db19014d13
      - path: source/toolkit/internal/cli/monitor.go
        blob: 254167038dc8
      - path: source/toolkit/internal/cli/monitor_test.go
        blob: 40c444d195f1
      - path: source/toolkit/internal/cli/paths.go
        blob: 000206d72e38
      - path: source/toolkit/internal/cli/paths_test.go
        blob: 8fbab749e77f
      - path: source/toolkit/internal/cli/plan.go
        blob: 84f9f49002dc
      - path: source/toolkit/internal/cli/prwait.go
        blob: 832318e314ae
      - path: source/toolkit/internal/cli/pty_darwin_test.go
        blob: cf750831f9c9
      - path: source/toolkit/internal/cli/pty_linux_test.go
        blob: fe43967634ae
      - path: source/toolkit/internal/cli/render.go
        blob: ead4588ee0e5
      - path: source/toolkit/internal/cli/render_error_test.go
        blob: f1239357ac1b
      - path: source/toolkit/internal/cli/render_with.go
        blob: 38c99426cfdb
      - path: source/toolkit/internal/cli/render_with_internal_test.go
        blob: d29b5ad69319
      - path: source/toolkit/internal/cli/resolve_input_internal_test.go
        blob: da0a45514087
      - path: source/toolkit/internal/cli/root.go
        blob: 184ff905283a
      - path: source/toolkit/internal/cli/status.go
        blob: 1d6ca937807a
      - path: source/toolkit/internal/cli/stdin_terminal_test.go
        blob: 8d49c53e7e24
      - path: source/toolkit/internal/cli/sync.go
        blob: 39d4c91b424e
      - path: source/toolkit/internal/cli/sync_stale_test.go
        blob: 45a9c7cba741
      - path: source/toolkit/internal/cli/update.go
        blob: 6e943fc66f0b
      - path: source/toolkit/internal/cli/update_completion_test.go
        blob: 93ae70a6a814
      - path: source/toolkit/internal/cli/usage.go
        blob: 7406df188d6a
      - path: source/toolkit/internal/cli/usage_login.go
        blob: 62622f2126be
      - path: source/toolkit/internal/cli/usage_login_internal_test.go
        blob: 695ee77b356f
      - path: source/toolkit/internal/cli/workflow.go
        blob: 1f8331566a35
confidence: verified
---

`LiveProvider` resolves user-supplied refs with `git ls-remote`; `FrozenProvider` serves strictly
from the lockfile and never resolves (it may fetch a pinned commit into the cache).

Live resolution in `source/toolkit/internal/cli/`:

- `lock.go:64` and the relock branch of `sync.go:71`, through `NewLiveProvider`;
- `render --with`, for the ephemeral stack's refs only and lock-first (`render.go:77-83`); the entry
  manifest still reads the lockfile alone, see [[only-an-ephemeral-walk-resolves-live]];
- `bump check`, which probes candidate tags through `bump.NewLive` (`bumpcheck.go:258`, `:401`) beside a
  frozen base.

`fetch.go:59`, `plan.go:59`, `render.go:105`, `status.go:99`, `sync.go:95` and `workflow.go:110`
construct the frozen provider, and `codereview_stacknotes.go:87` the cache-only one, so a CI run that
has a lockfile can hydrate and render without a ref ever being re-resolved — that is what makes the
committed lockfile authoritative rather than advisory.

Picking the wrong provider in a new command does not fail loudly. It quietly turns a
reproducible command into one whose output depends on what a branch points at today. Check with
`grep -rn "NewLiveProvider\|NewFrozenProvider\|bump.NewLive" source/toolkit/internal/cli`.

The anchor is a glob because the claim quantifies over the directory: what falsifies it is a *new*
command file. See `docs/adr/0005-glob-anchors-mark-quantified-claims.md`.
