---
name: only-lock-resolves-refs
kind: invariant
description: Only lock, sync's relock, render --with and bump check resolve a ref live; every other command that resolves a plan uses a lockfile-only provider, so it never re-resolves a ref.
anchors:
  - path: source/toolkit/internal/cli/*.go
    matches:
      - path: source/toolkit/internal/cli/app.go
        blob: 85d3f53ea5c1
      - path: source/toolkit/internal/cli/backlog.go
        blob: dd1ad591bb7b
      - path: source/toolkit/internal/cli/backlog_errors_test.go
        blob: ca8325c2d1bb
      - path: source/toolkit/internal/cli/backlog_state.go
        blob: 34b4484f0296
      - path: source/toolkit/internal/cli/backlog_state_test.go
        blob: 2452f7cb0a02
      - path: source/toolkit/internal/cli/bump.go
        blob: 8fa4f7d48086
      - path: source/toolkit/internal/cli/bumpcheck.go
        blob: 6be1f8a6fa3b
      - path: source/toolkit/internal/cli/bumpcheck_catalog_internal_test.go
        blob: 6f6874ab83fe
      - path: source/toolkit/internal/cli/bumpcheck_concurrency_test.go
        blob: b025aa162a79
      - path: source/toolkit/internal/cli/cloud.go
        blob: 12b45c4d326f
      - path: source/toolkit/internal/cli/codereview.go
        blob: ac98471b0865
      - path: source/toolkit/internal/cli/codereview_accept.go
        blob: b9d27f0f4e9d
      - path: source/toolkit/internal/cli/codereview_answers.go
        blob: e4b2fa6307e9
      - path: source/toolkit/internal/cli/codereview_answers_test.go
        blob: 2e0a88fa42c9
      - path: source/toolkit/internal/cli/codereview_approve.go
        blob: dc90085a7125
      - path: source/toolkit/internal/cli/codereview_approve_test.go
        blob: 95a8cb4620aa
      - path: source/toolkit/internal/cli/codereview_ask.go
        blob: 5b0334cc8f24
      - path: source/toolkit/internal/cli/codereview_ask_test.go
        blob: 33c9f965c374
      - path: source/toolkit/internal/cli/codereview_carry.go
        blob: 74d9237efc03
      - path: source/toolkit/internal/cli/codereview_carry_test.go
        blob: bf2a8163517a
      - path: source/toolkit/internal/cli/codereview_explain_test.go
        blob: 9bcc4c557d7b
      - path: source/toolkit/internal/cli/codereview_init.go
        blob: 76b0b3095373
      - path: source/toolkit/internal/cli/codereview_init_test.go
        blob: 644a57fe6dbe
      - path: source/toolkit/internal/cli/codereview_initialize.go
        blob: 324e51120083
      - path: source/toolkit/internal/cli/codereview_json_test.go
        blob: ded332ea097e
      - path: source/toolkit/internal/cli/codereview_loop.go
        blob: f0f7bf08fe02
      - path: source/toolkit/internal/cli/codereview_loop_rules_base_test.go
        blob: ae9f28e7d96f
      - path: source/toolkit/internal/cli/codereview_loop_run.go
        blob: e8517262b527
      - path: source/toolkit/internal/cli/codereview_loop_run_errors_test.go
        blob: dcfd9cff3330
      - path: source/toolkit/internal/cli/codereview_loop_run_lock_unix_test.go
        blob: 25b9ce9b2b8a
      - path: source/toolkit/internal/cli/codereview_loop_run_test.go
        blob: 9cf14a8f9e85
      - path: source/toolkit/internal/cli/codereview_notes.go
        blob: 7b12f99bad23
      - path: source/toolkit/internal/cli/codereview_notes_test.go
        blob: 76bb3360f138
      - path: source/toolkit/internal/cli/codereview_post.go
        blob: 0a3574123d9e
      - path: source/toolkit/internal/cli/codereview_post_test.go
        blob: cd0419e2c774
      - path: source/toolkit/internal/cli/codereview_pr.go
        blob: c57a27d7d932
      - path: source/toolkit/internal/cli/codereview_pr_test.go
        blob: b597a1dd3aef
      - path: source/toolkit/internal/cli/codereview_result.go
        blob: 1d8f55eca047
      - path: source/toolkit/internal/cli/codereview_result_test.go
        blob: 62380ad576d6
      - path: source/toolkit/internal/cli/codereview_run.go
        blob: 34b59faa15c5
      - path: source/toolkit/internal/cli/codereview_run_errors_test.go
        blob: ccde1107ece9
      - path: source/toolkit/internal/cli/codereview_scope_test.go
        blob: 87f57fcdf504
      - path: source/toolkit/internal/cli/codereview_shared_test.go
        blob: 59f184b73f21
      - path: source/toolkit/internal/cli/codereview_stacked_test.go
        blob: cab599b7f903
      - path: source/toolkit/internal/cli/codereview_stacknotes.go
        blob: 58538e4fd142
      - path: source/toolkit/internal/cli/codereview_stacknotes_lockfile_test.go
        blob: b4ba6e68cfe5
      - path: source/toolkit/internal/cli/codereview_stacknotes_test.go
        blob: 9e61128ecff3
      - path: source/toolkit/internal/cli/codereview_threads_test.go
        blob: 6c7f3f6b55d3
      - path: source/toolkit/internal/cli/codereview_triage.go
        blob: b273d62f5c9c
      - path: source/toolkit/internal/cli/fetch.go
        blob: e25dbd98c1e9
      - path: source/toolkit/internal/cli/guard.go
        blob: 13637e196db9
      - path: source/toolkit/internal/cli/home_test.go
        blob: 3a5ec85fabd9
      - path: source/toolkit/internal/cli/init.go
        blob: 7049822bf456
      - path: source/toolkit/internal/cli/init_scaffold_test.go
        blob: 5448b5f56b35
      - path: source/toolkit/internal/cli/interrupt_internal_test.go
        blob: 3c8768ec7380
      - path: source/toolkit/internal/cli/jsonout.go
        blob: 848b3f8ffd7d
      - path: source/toolkit/internal/cli/lands_on_test.go
        blob: 31e75dc55329
      - path: source/toolkit/internal/cli/lock.go
        blob: d7d7d3f76e71
      - path: source/toolkit/internal/cli/main_test.go
        blob: 76f491bb2e1b
      - path: source/toolkit/internal/cli/manifestflags.go
        blob: 6851f0642ec6
      - path: source/toolkit/internal/cli/memory.go
        blob: d00be14f3de8
      - path: source/toolkit/internal/cli/memory_curate_report_test.go
        blob: 25db19014d13
      - path: source/toolkit/internal/cli/monitor.go
        blob: c901f12db865
      - path: source/toolkit/internal/cli/monitor_status.go
        blob: 8d0672097c4a
      - path: source/toolkit/internal/cli/monitor_test.go
        blob: 40c444d195f1
      - path: source/toolkit/internal/cli/paths.go
        blob: 000206d72e38
      - path: source/toolkit/internal/cli/paths_test.go
        blob: 8fbab749e77f
      - path: source/toolkit/internal/cli/plan.go
        blob: c9e50a2a0479
      - path: source/toolkit/internal/cli/projectfile.go
        blob: 487a7cd2e8d8
      - path: source/toolkit/internal/cli/prthreads.go
        blob: 58fef2784451
      - path: source/toolkit/internal/cli/prwait.go
        blob: 818751d5c782
      - path: source/toolkit/internal/cli/pty_darwin_test.go
        blob: cf750831f9c9
      - path: source/toolkit/internal/cli/pty_linux_test.go
        blob: fe43967634ae
      - path: source/toolkit/internal/cli/render.go
        blob: 9ad59432bb10
      - path: source/toolkit/internal/cli/render_error_test.go
        blob: f1239357ac1b
      - path: source/toolkit/internal/cli/render_with.go
        blob: bd4ccfd84bde
      - path: source/toolkit/internal/cli/render_with_internal_test.go
        blob: 1618e458ff3b
      - path: source/toolkit/internal/cli/resolve_input_internal_test.go
        blob: da0a45514087
      - path: source/toolkit/internal/cli/root.go
        blob: 184ff905283a
      - path: source/toolkit/internal/cli/session.go
        blob: 7ab2695e94e1
      - path: source/toolkit/internal/cli/session_internal_test.go
        blob: "026642426571"
      - path: source/toolkit/internal/cli/session_prompt.go
        blob: 283ffd3daa56
      - path: source/toolkit/internal/cli/session_prompt_test.go
        blob: a1e26f3d96e5
      - path: source/toolkit/internal/cli/sessionmonitor.go
        blob: 73b437283471
      - path: source/toolkit/internal/cli/sessionmonitor_test.go
        blob: aaea232cf692
      - path: source/toolkit/internal/cli/status.go
        blob: f0be424a664b
      - path: source/toolkit/internal/cli/stdin_terminal_test.go
        blob: 8d49c53e7e24
      - path: source/toolkit/internal/cli/sync.go
        blob: 7370fbdbc6d9
      - path: source/toolkit/internal/cli/sync_stale_test.go
        blob: 5e6ba3a2e17a
      - path: source/toolkit/internal/cli/update.go
        blob: 6e943fc66f0b
      - path: source/toolkit/internal/cli/update_completion_test.go
        blob: 93ae70a6a814
      - path: source/toolkit/internal/cli/usage.go
        blob: 7406df188d6a
      - path: source/toolkit/internal/cli/usage_login.go
        blob: 362ddcd2edc9
      - path: source/toolkit/internal/cli/usage_login_internal_test.go
        blob: 695ee77b356f
      - path: source/toolkit/internal/cli/workflow.go
        blob: 3e55996425b9
confidence: verified
---

`LiveProvider` resolves user-supplied refs with `git ls-remote`; `FrozenProvider` serves strictly
from the lockfile and never resolves (it may fetch a pinned commit into the cache).

Live resolution in `source/toolkit/internal/cli/`:

- `lock.go:65` and the relock branch of `sync.go:94`, through `NewLiveProvider`;
- `render --with`, for the ephemeral stack's refs only and lock-first (`NewLockFirstProvider`,
  `render_with.go:195`); the entry manifest still reads the lockfile alone, see
  [[only-an-ephemeral-walk-resolves-live]];
- `bump check`, which probes candidate tags through `bump.NewLive` (`bumpcheck.go:259`, `:405`) beside a
  frozen base.

`fetch.go:59`, `plan.go:59`, `render.go:113`, `status.go:106`, `sync.go:78` and `workflow.go:110`
construct the frozen provider, and `codereview_stacknotes.go:93` the cache-only one, so a CI run that
has a lockfile can hydrate and render without a ref ever being re-resolved — that is what makes the
committed lockfile authoritative rather than advisory.

Picking the wrong provider in a new command does not fail loudly. It quietly turns a
reproducible command into one whose output depends on what a branch points at today. Check with
`grep -rnE "NewLiveProvider|NewLockFirstProvider|NewFrozenProvider|bump.NewLive" source/toolkit/internal/cli`.

The anchor is a glob because the claim quantifies over the directory: what falsifies it is a *new*
command file. See `docs/adr/0005-glob-anchors-mark-quantified-claims.md`.
