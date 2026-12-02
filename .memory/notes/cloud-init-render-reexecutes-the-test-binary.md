---
name: cloud-init-render-reexecutes-the-test-binary
kind: gotcha
description: cloud init --render runs os.Executable, which under go test is the test binary, so a CLI test that points --render-root at a renderable checkout re-runs its own suite.
anchors:
  - path: source/toolkit/internal/cloudinit/render.go
    blob: 642121247b38
  - path: source/toolkit/internal/cloudinit/tests/main_test.go
    blob: c1300b841ac9
  - path: source/toolkit/internal/cli/tests/cloud_init_test.go
    blob: 6def5162b64d
confidence: verified
---

The render runs `<agtk> render` in each checkout, where `agtk` is `Options.Executable` or, when
that is empty, `os.Executable()` (`source/toolkit/internal/cloudinit/render.go:60-62`, the exec
at `:142`). Under `go test` that executable is the test binary.

`source/toolkit/internal/cloudinit/tests/main_test.go:16-21` makes that useful: with
`AGTK_CLOUDINIT_TEST_ACT_AS_AGTK=1` in the child's environment, `TestMain` calls `cli.Execute()`
instead of `m.Run()`, so a test exercises the real `agtk render` without building agtk.

`source/toolkit/internal/cli/tests` has no such `TestMain`. A CLI test whose `--render-root`
holds a checkout the command accepts would run the CLI test binary with the argument `render`,
which runs the whole suite again. The tests there use only an empty root, the unconfigured path,
or an unlistable root (`source/toolkit/internal/cli/tests/cloud_init_test.go:203-205`, `:229`,
`:248`). A test that needs a render to start names a stub through `Options.Executable`
(`source/toolkit/internal/cloudinit/cloudinit.go:64-66`), as `fakeAgtk` does at
`source/toolkit/internal/cloudinit/tests/render_test.go:390`.

Every test of the command also builds its environment explicitly: the `AGTK_*` variables
emptied, a temp `HOME`, `GIT_CONFIG_GLOBAL` unset (`cloud_init_test.go:22-36`). One that
inherited a real session's variables would write to the real `~/.gitconfig` and `~/.ssh`.
