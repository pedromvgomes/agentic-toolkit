---
about: "The parent-help-exits-0 behaviour on an unknown subcommand --help is cobra-era; a vipengele-built agtk exits 2, but older binaries in the field still behave the old way, so the fold probe stays"
saw:
  - definitions/skills/open-pr/SKILL.md
  - source/toolkit/internal/cli/tests/memory_candidate_prose_render_test.go
  - source/toolkit/internal/cli/tests/testdata/help-probes.txt
targets: help-probe-cannot-detect-a-missing-subcommand
verdict: still-true
---
The `Args: cobra.NoArgs` mechanism is gone, but the consequence for callers holds because rendered skills
meet older binaries: the probe `agtk memory hits fold --help 2>&1 | grep -q -- '--check'` is still in
the test (`cli/tests/memory_candidate_prose_render_test.go:68`, fake old binary `:113-135`) and
`memory hits fold` is in `testdata/help-probes.txt`. Observed on this branch's binary: `agtk memory
bogus --help` exits 2 with nothing on stdout, so on a new binary a status probe would work; on a
binary from the cobra era it exits 0 with the parent help. Keep matching output, not status. Old-binary
behaviour measured by the note (0.17.0) not re-measured.
