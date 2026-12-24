---
name: no-shared-git-fixture-helper
kind: gotcha
description: internal/gitfixture is a shared builder only for bare file:// remotes with dated refs; a test needing a working checkout still copies one of many hand-rolled per-package builders, six of them called newRepo.
anchors:
  - path: source/toolkit/internal/gitfixture/gitfixture.go
    blob: 88d0012cfae0
  - path: source/toolkit/internal/cli/tests/helpers_test.go
    blob: f9c4711d35cb
  - path: source/toolkit/internal/review/tests/repo_test.go
    blob: 9ed0235a997c
  - path: source/toolkit/internal/reviewrun/tests/repo_test.go
    blob: 1aada348013e
confidence: verified
---

Look at `source/toolkit/internal/gitfixture` first. `gitfixture.New(t)`
(`gitfixture.go:27`) builds a bare `file://` remote with `Commit`, `Branch`, `Tag` and `AnnotatedTag`
at controlled dates, and the `bump`, `sourcestore` and bump-check CLI tests use it. It has no method
for committing a symlink and no working checkout to run agtk in.

Everything else is still hand-rolled per package and shares no code. Near-identical `newRepo` helpers:
`gitremote/tests/repo_test.go:14`, `review/tests/repo_test.go:22`, `reviewrun/tests/repo_test.go:22`,
`reviewloop/helpers_test.go:26`, `triagecheck/checker_test.go:32`; `cloudinit/tests/helpers_test.go:119`
has a sixth function of that name returning a path instead of a `*repo`. Others under different names include
`newGitRepo` (`reviewrun/run_test.go:41`), `prRepo` (`cli/codereview_pr_test.go:74`), `buildScopeRepo`
(`cli/codereview_scope_test.go:23`), `initRepo` (`cli/codereview_init_test.go:17`), `reviewRepo`
(`cli/tests/codereview_run_test.go:13`) and `fixtureRepoFromDir` (`cli/tests/helpers_test.go:38`).
Nothing cross-checks them, so they drift silently.

Do not trust this list or the anchors to be complete; re-derive it with
`grep -rln 'exec.Command("git"' --include='*_test.go' source/toolkit/internal`. A glob over the CLI test
directories was tried as an anchor and reverted: it went stale on every unrelated test edit.
