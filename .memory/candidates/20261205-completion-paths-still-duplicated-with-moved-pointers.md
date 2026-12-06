---
about: "Completion install paths are still encoded in both install.sh and completioninstall; pointers moved"
saw:
  - install.sh
  - source/toolkit/internal/completioninstall/install.go
targets: completion-paths-are-implemented-twice
verdict: still-true
---
Both copies still exist. Shell: `completion_path()` `install.sh:220`, `completion_note()` `:238`,
`install_completion()` `:251`, `AGTK_NO_COMPLETION` read `:252`. Go: `resolvePath`
`completioninstall/install.go:194`, `Install` `:90`, opt-out `:95` (`EnvNoCompletion` `:32`). The package
is still `install.go` and `install_test.go` only. The caller is no longer `update.go:124`: it is
`refreshCompletion` in `cli/update.go:55-79`.
