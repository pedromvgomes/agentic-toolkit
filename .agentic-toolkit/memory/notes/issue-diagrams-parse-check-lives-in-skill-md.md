---
name: issue-diagrams-parse-check-lives-in-skill-md
kind: rationale
description: The issue-diagrams parse script and its npm pin sit in SKILL.md, not references/, because planning commands can read only the SKILL.md; bumping mermaid or jsdom means recomputing the embedded hash.
anchors:
  - path: .agentic-toolkit/catalog/skills/issue-diagrams/SKILL.md
    blob: 4f00cca0967e
  - path: source/toolkit/internal/cli/tests/default_stack_render_test.go
    blob: 6d02879986b3
  - path: source/toolkit/internal/cli/tests/initiative_flow_stack_render_test.go
    blob: 68bcbbf1a35f
confidence: verified
---

The planning commands may `Read` only the domain documents and `settle-decisions`
(`domainDocumentPatterns`, `source/toolkit/internal/cli/tests/initiative_flow_stack_render_test.go:113`,
asserted at `:145`). Invoking a skill gives them its `SKILL.md` and nothing else
(`source/toolkit/internal/cli/tests/default_stack_render_test.go:50-51`). So anything such a session
must run has to be in the skill's body; moving it to `references/` to save size breaks it.

The install is pinned by one SHA-256 over the sorted `name@version integrity` lines of an npm
resolution cut off at a fixed `--before` date
(`.agentic-toolkit/catalog/skills/issue-diagrams/SKILL.md:118-126`, `:135`). Changing a version means
recomputing that hash with the skill's own commands and updating
`TestTheIssueDiagramsSkillCarriesItsParseCheckInItsBody` (`default_stack_render_test.go:63`), which
asserts the pins, the hash and the `&&` chain.

Run those commands with `cd "$dir"`, never `npm --prefix "$dir"`: from inside another project,
`--prefix` records that project as a link in the lockfile and `npm ci` then refuses it
(`SKILL.md:142-143`).
