---
name: skill-render-tests-read-references-with-skill-md
kind: gotcha
description: Stack-render tests read a skill's SKILL.md together with its references, so a phrase is pinned wherever the skill keeps it, but tests that slice by heading must add the reference text by hand.
anchors:
  - path: source/toolkit/internal/cli/tests/feature_flow_stack_render_test.go
    blob: 785a4bd5d4e4
  - path: source/toolkit/internal/cli/tests/skill_size_budget_test.go
    blob: c22fcdd1da1a
confidence: verified
---

`readRendered` (`feature_flow_stack_render_test.go:651`) appends every `references/*.md` of the skill to a `SKILL.md` it
reads, so moving text into a reference does not break a test that looks for a phrase anywhere in the skill.
`section(t, text, at, until)` (`:1615`) slices by heading, though, and the appended reference text follows the last
heading: a test that checks step 4, step 5, step 7 or the stop table must add `flatReference` (`:1848`) or `stopTable`
(`:1855`) to what `section` returned. `TestNoSkillBodyExceedsItsSizeBudget` caps every `SKILL.md` at 24 KB, with a
lower-only ceiling per skill in `skillBodyExceptions` (`skill_size_budget_test.go:17`).
