---
about: "Stack-render tests read a skill's SKILL.md together with its references/*.md, so a rule is pinned wherever the skill keeps it, but tests that slice by SKILL.md heading need the reference text added by hand"
saw:
  - source/toolkit/internal/cli/tests/feature_flow_stack_render_test.go
  - source/toolkit/internal/cli/tests/skill_size_budget_test.go
  - definitions/skills/implement-backlog-item/SKILL.md
---

`readRendered` in `feature_flow_stack_render_test.go` appends every `references/*.md` of the skill to a `SKILL.md` it reads, so moving text into a reference does not break a test that looks for a phrase anywhere in the skill. `section(t, text, at, until)` slices by heading, though, and the appended reference text follows the last heading: a test that checks step 4, step 5, step 7 or the stop table must add `flatReference(t, apply, skill, name)` or `stopTable(t, apply)` to what `section` returned. `TestNoSkillBodyExceedsItsSizeBudget` caps every `SKILL.md` at 24 KB, with a lower-only ceiling per skill in `skillBodyExceptions`.
