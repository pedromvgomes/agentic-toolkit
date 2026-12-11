---
about: "The issue-diagrams parse script and its dependency pin live in SKILL.md because planning commands cannot open a skill's references/ files"
saw:
  - .agentic-toolkit/catalog/skills/issue-diagrams/SKILL.md
  - source/toolkit/internal/cli/tests/default_stack_render_test.go
  - source/toolkit/internal/cli/tests/initiative_flow_stack_render_test.go
---

The planning commands grant `Read` only for the domain documents and `settle-decisions`, and a test in `initiative_flow_stack_render_test.go` asserts that grant. Invoking a skill loads its `SKILL.md` and nothing else, so anything a command's session must run, here the mermaid parse script, has to be in `.agentic-toolkit/catalog/skills/issue-diagrams/SKILL.md` itself and never in a `references/` file.

The skill's install is pinned by one embedded SHA-256 over the sorted `name@version integrity` lines of an npm resolution cut off at a fixed `--before` date, checked by `pin.mjs` before `npm ci` runs. A full lockfile does not fit the skill size budget. Changing the `mermaid` or `jsdom` version therefore means recomputing that hash with the exact commands in the skill, and `TestTheIssueDiagramsSkillCarriesItsParseCheckInItsBody` in `default_stack_render_test.go` asserts the pins, the hash and the `&&` chain, so it fails until both are updated together.
