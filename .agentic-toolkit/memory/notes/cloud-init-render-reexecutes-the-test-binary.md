---
name: cloud-init-render-reexecutes-the-test-binary
kind: gotcha
description: cloud init --render runs os.Executable, which under go test is the test binary, so a CLI test that points --render-root at a renderable checkout re-runs its own suite.
anchors:
  - path: source/toolkit/internal/cloudinit/render.go
    blob: 8f7d9327b4f4
  - path: source/toolkit/internal/cloudinit/tests/main_test.go
    blob: c1300b841ac9
  - path: source/toolkit/internal/cli/tests/binary_test.go
    blob: edda27b46b65
  - path: source/toolkit/internal/cli/tests/cloud_init_test.go
    blob: 8dfd5d49af1d
confidence: verified
---

The render runs `<agtk> render` in each checkout, where `agtk` is `Options.Executable` or, when
that is empty, `os.Executable()` (`source/toolkit/internal/cloudinit/render.go:61-66`, the exec
at `:148`). Under `go test` that executable is the test binary.

`source/toolkit/internal/cloudinit/tests/main_test.go:16` makes that useful: with
`AGTK_CLOUDINIT_TEST_ACT_AS_AGTK=1` in the child's environment, `TestMain` acts as agtk
instead of running tests, so a test exercises the real `agtk render` without building agtk.

The CLI tests package has its own `TestMain` (`source/toolkit/internal/cli/tests/binary_test.go:26`),
but it acts as agtk only under `AGTK_CLI_TESTS_ACT_AS_AGTK=1` or for the arguments `monitor run`.
`runCloud` runs the command in-process without that variable (`cloud_init_test.go:39-45`), so a
`--render-root` holding a checkout the command accepts would run the test binary with the argument
`render`, which runs the whole suite again. The tests there point it at roots with nothing to render
(`:166`, `:180`, `:204`). A test that needs a render to start names a stub through
`Options.Executable` (`source/toolkit/internal/cloudinit/cloudinit.go:64-66`), as `fakeAgtk` does
(`source/toolkit/internal/cloudinit/tests/render_test.go:94`).

Every test of the command also isolates its environment: the `AGTK_*` variables emptied, a temp
`HOME`, `GIT_CONFIG_GLOBAL` unset (`cloud_init_test.go:18-37`). One that inherited a real session's
variables would write to the real `~/.gitconfig` and `~/.ssh`. See [[cli-tests-act-as-agtk]].
