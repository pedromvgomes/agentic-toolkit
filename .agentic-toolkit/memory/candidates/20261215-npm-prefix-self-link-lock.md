---
about: "The issue-diagrams install chain runs npm from inside the temp directory because npm --prefix from another project writes a self-linking lockfile"
saw:
  - .agentic-toolkit/catalog/skills/issue-diagrams/SKILL.md
  - source/toolkit/internal/cli/tests/default_stack_render_test.go
---

The install chain in `.agentic-toolkit/catalog/skills/issue-diagrams/SKILL.md` does `cd "$dir"` and never passes `--prefix`. Run from inside another project (the repo), `npm install --prefix "$dir" --package-lock-only` records that project as a `link` in the lockfile; `pin.mjs` still reports `pinned`, but `npm ci` fails with "Missing: jsdom@31.2.0 from lock file", so the diagram check never runs. `default_stack_render_test.go` pins the command text.
