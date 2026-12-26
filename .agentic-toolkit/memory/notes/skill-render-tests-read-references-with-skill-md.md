---
name: skill-render-tests-read-references-with-skill-md
kind: gotcha
description: Stack-render tests read a skill's SKILL.md together with its references, so a phrase is pinned wherever the skill keeps it, but tests that slice by heading must add the reference text by hand.
anchors:
  - path: source/toolkit/internal/cli/tests/feature_flow_stack_render_test.go
    blob: b973060a4b4b
  - path: source/toolkit/internal/cli/tests/skill_size_budget_test.go
    blob: fe107f7a69e3
confidence: verified
---

`readRendered` (`feature_flow_stack_render_test.go:688`) appends every `references/*.md` of the skill to a `SKILL.md` it
reads, so moving text into a reference does not break a test that looks for a phrase anywhere in the skill.
`section(t, text, at, until)` (`:1713`) slices by heading, though, and the appended reference text follows the last
heading: a test that checks one step or the stop table must add `flatReference` (`:1946`) or `stopTable` (`:1953`) to
what `section` returned.

`TestNoSkillBodyExceedsItsSizeBudget` (`skill_size_budget_test.go:21`) caps every catalog `SKILL.md` at 24 KB, with a
lower-only ceiling per skill in `skillBodyExceptions` (`:17`; `implement-backlog-item` at 40 KB, which it nearly fills),
so long text has to go into `references/`.
