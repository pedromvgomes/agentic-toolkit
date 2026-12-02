---
name: getwd-does-not-fail-for-a-removed-directory-on-darwin
kind: gotcha
description: os.Getwd still returns a path after the working directory is removed on darwin, so cloud init's resolve-the-working-directory failure is provoked only on Linux and its test skips on darwin.
anchors:
  - path: source/toolkit/internal/cloudinit/git.go
    blob: c0190bbb31f3
  - path: source/toolkit/internal/cloudinit/tests/options_test.go
    blob: 6ca5784d774f
  - path: source/toolkit/internal/cloudinit/tests/render_test.go
    blob: 85a1f309ada9
confidence: verified
---

`workTree` returns "cloud init: resolve the working directory" when `os.Getwd` fails
(`source/toolkit/internal/cloudinit/git.go:57-59`). On darwin that call still yields a path
after the directory is removed, and after search permission is taken from its parent, so the
failure moves to a later `git` call. The test for the branch skips on darwin and runs on the
Linux CI host (`source/toolkit/internal/cloudinit/tests/options_test.go:88-92`), and its
assertion accepts either message (`:101-105`). Probed on macOS by removal and by `chmod 0` of the
parent; a local green run there says nothing about this branch.

The same platform split bites a test that compares a fake executable's working directory with
git's `--show-toplevel`: on macOS the logical path is `/var/...` and git reports
`/private/var/...`, so the stub logs `pwd -P`
(`source/toolkit/internal/cloudinit/tests/render_test.go:390`).

See [[failure-injection-as-root-needs-rlimit-or-a-seam]] for the other way a failure branch
resists being provoked.
