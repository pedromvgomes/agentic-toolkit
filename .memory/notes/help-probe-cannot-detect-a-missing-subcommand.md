---
name: help-probe-cannot-detect-a-missing-subcommand
kind: gotcha
description: "A --help probe cannot tell whether an installed agtk has a subcommand: a cobra-era binary answers it with the parent help and exit 0, though a current binary exits 2."
anchors:
  - path: definitions/skills/open-pr/SKILL.md
    blob: 1300ca5c4c13
  - path: source/toolkit/internal/cli/tests/memory_candidate_prose_render_test.go
    blob: 65587d0c8207
  - path: source/toolkit/internal/cli/tests/testdata/help-probes.txt
    blob: af177a210ee5
confidence: suspect
---

On a current (vipengele-built) binary `agtk memory bogus --help` exits 2 with nothing on stdout, so a status probe would
work there. Rendered skills meet older binaries, though: a cobra-era binary (measured on 0.17.0, not re-measured) handles
the help flag before validating arguments, so `memory hits --help` and `memory hits fold --help` print the parent
`memory` help and exit 0. A probe of the form `agtk memory <sub> --help >/dev/null 2>&1` therefore passes on exactly the
binaries it should reject. Match output, not status: `agtk memory hits fold --help 2>&1 | grep -q -- '--check'`, still
in `definitions/skills/open-pr/SKILL.md` and exercised by `memory_candidate_prose_render_test.go:68` with fake old
binaries (`:113-135`); `memory hits fold` is in `testdata/help-probes.txt`. See [[hook-must-tolerate-an-older-agtk]].
