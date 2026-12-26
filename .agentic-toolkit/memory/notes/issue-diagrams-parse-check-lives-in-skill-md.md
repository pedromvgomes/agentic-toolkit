---
name: issue-diagrams-parse-check-lives-in-skill-md
kind: rationale
description: The issue-diagrams parse script and its npm pin sit in SKILL.md, not references/, because planning commands can read only the SKILL.md; bumping mermaid or jsdom means recomputing the embedded hash.
anchors:
  - path: .agentic-toolkit/catalog/skills/issue-diagrams/SKILL.md
    blob: b89b3a07ea9e
  - path: source/toolkit/internal/cli/tests/default_stack_render_test.go
    blob: fbf56835ef08
  - path: source/toolkit/internal/cli/tests/initiative_flow_stack_render_test.go
    blob: aeaa90efdd58
confidence: suspect
---

The planning commands are granted `Read` only on the domain documents and `settle-decisions`
(`domainDocumentPatterns`, `source/toolkit/internal/cli/tests/initiative_flow_stack_render_test.go:313`,
asserted at `:345`). Invoking a skill gives them its `SKILL.md` and nothing else
(`source/toolkit/internal/cli/tests/default_stack_render_test.go:56-57`). So anything such a session
must run has to be in the skill's body; moving it to `references/` to save size breaks it. How hard
that limit is depends on [[allowed-tools-preapproves-and-does-not-restrict]].

The install is pinned by one SHA-256 over the sorted `name@version integrity` lines of an npm
resolution cut off at a fixed `--before` date
(`.agentic-toolkit/catalog/skills/issue-diagrams/SKILL.md:120-128`, `:137`). Changing a version means
recomputing that hash with the skill's own commands and updating
`TestTheIssueDiagramsSkillCarriesItsParseCheckInItsBody` (`default_stack_render_test.go:69`), which
asserts the pins, the hash and the `&&` chain.

Run those commands with `cd "$dir"`, never `npm --prefix "$dir"`: from inside another project,
`--prefix` records that project as a link in the lockfile and `npm ci` then refuses it
(`SKILL.md:144-145`).
