---
about: "This repo's review manifest has no bugfix-lines escalation, and a named panel does not avoid an unreadable rule"
saw:
  - .agentic-toolkit/code-review/manifest.yaml
  - source/toolkit/internal/review/selection.go
---

`.agentic-toolkit/code-review/manifest.yaml` escalates on `migrations`, `ci-cd` and `iac` only. It carries no `bugfix-lines` signal: that signal walks git history over every changed hunk under a 200-hunk budget, a wide change exhausts the budget, and `review.Select` returns an error for a rule it cannot read when the manifest is not the embedded default (`selection.go`, the `undecided && !m.Builtin` branch). A named `--panel` does not avoid it: every escalation rule is evaluated before the override decides the panel, so the override only stops a fired rule from raising the panel. The embedded default (`source/toolkit/internal/review/default.yaml`) still lists `bugfix-lines` and skips the rule when it cannot be read; making a repo's own manifest do the same is issue 373.
