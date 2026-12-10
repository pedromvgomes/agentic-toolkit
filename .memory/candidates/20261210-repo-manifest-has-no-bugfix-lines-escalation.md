---
about: "This repo reviews with the embedded default manifest, which escalates on auth, crypto, concurrency, sensitive-data and ci-cd only"
saw:
  - source/toolkit/internal/review/default.yaml
  - source/toolkit/internal/review/selection.go
---

This repo declares no `.agentic-toolkit/code-review/manifest.yaml`, so every review uses the manifest embedded in the binary (`source/toolkit/internal/review/default.yaml`, `Builtin`). Its `escalate:` rules raise to the `secured` panels on `auth`, `crypto`, `concurrency`, `sensitive-data` and `ci-cd`. The history signals (`fix-revert`, `bugfix-lines`), `migrations`, `iac` and the `referencing_files` count are still signals a custom manifest can name, and the default no longer does.

The reason is `review.Select` (`selection.go`, the `undecided && !m.Builtin` branch): a rule whose signal cannot be read is skipped and reported for the embedded default, and is an error for a manifest a repo wrote. `fix-revert` and `bugfix-lines` read git history under a 200-hunk budget that a wide change exhausts, and `referencing_files` is unavailable for a file type the build does not recognise, so a repo-written manifest naming any of them refuses to plan the review of a wide change. A named `--panel` does not avoid it, because every rule is evaluated before the override decides the panel. `agtk code-review init` writes the default verbatim, so a repo that adopts a custom manifest from it inherits only the five signals above.
