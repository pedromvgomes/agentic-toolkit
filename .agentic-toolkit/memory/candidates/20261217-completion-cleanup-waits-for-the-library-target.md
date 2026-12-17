---
about: "The earlier-completion cleanup removes the old agtk file only once the library's target exists, and writes its once-only marker only when nothing is left to wait on"
saw:
  - source/toolkit/internal/cli/completion_cleanup.go
  - source/toolkit/internal/cli/completion_cleanup_test.go
---

The updating binary is the old one, so the first command of the new binary finds the earlier completion file and no file at `completioninstall.Target`. `cleanUpEarlierCompletion` in `source/toolkit/internal/cli/completion_cleanup.go` therefore returns without a marker while an agtk-owned earlier file exists and the target does not: removing it then would leave the user with no completion. It writes the marker as soon as there is nothing to wait on, because the marker is what keeps this pre-run hook to one stat on every later command. For zsh it also writes no marker while `brew --prefix` gives nothing and a candidate brew directory (`zshBrewPrefixes`, `$HOMEBREW_PREFIX`) holds agtk's `_agtk`: brew may be missing from PATH in a git hook, and the real earlier location is then unknown.
