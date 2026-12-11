---
name: non-builtin-manifest-hard-fails-undecided-escalate
kind: gotcha
description: A repo-authored code-review manifest hard-errors when an escalate rule cannot be evaluated, where the embedded default skips it; this repo has no such manifest and its default names no history signals.
anchors:
  - path: source/toolkit/internal/review/selection.go
    blob: 2e669338b522
  - path: source/toolkit/internal/review/manifest.go
    blob: 2f0b77375bc8
  - path: source/toolkit/internal/review/default.yaml
    blob: 6ff853d6887b
confidence: verified
---

`selection.go:158`: `if undecided && !m.Builtin` returns an error ("Remove the rule, or narrow it
with `touches`"). The embedded default (`Builtin: true`, `manifest.go:85`) skips a rule it cannot
evaluate and reports it in `Skipped` (`selection.go:167`); a manifest loaded from a repo's own
`.agentic-toolkit/code-review/manifest.yaml` fails instead. Deliberate, but nothing tells a repo
copying the default to design around it.

This repo declares no `.agentic-toolkit/code-review/manifest.yaml` (that directory holds only
`notes/`), so every review here uses the embedded default. Its `escalate:` rules
(`default.yaml:75-84`) fire on `auth`, `crypto`, `concurrency`, `sensitive-data` and `ci-cd` only;
`default.yaml` contains no `fix-revert`, `bugfix-lines`, `migrations`, `iac` or `referencing_files`.
Those are signals a custom manifest can name, and they are the ones that can be undecided:
`fix-revert` and `bugfix-lines` read git history under a 200-hunk budget that a wide change
exhausts, and `referencing_files` is unavailable for a file type the build has no extractor for
(`language.go:61`). A repo-written manifest naming one refuses to plan the review of a wide change,
and a named `--panel` does not avoid it, because every rule is evaluated before the override
decides the panel. `agtk code-review init` writes the default verbatim, so a repo that starts from
it inherits only the five signals above.
