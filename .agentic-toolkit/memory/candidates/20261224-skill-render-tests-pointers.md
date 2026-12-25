---
about: "skill render tests still read references with SKILL.md; line pointers moved"
saw:
  - source/toolkit/internal/cli/tests/feature_flow_stack_render_test.go
  - source/toolkit/internal/cli/tests/skill_size_budget_test.go
targets: skill-render-tests-read-references-with-skill-md
verdict: still-true
---

readRendered `:683`, section `:1708` (note says :1669), flatReference `:1941` (note says :1902).
Budget 24 KB, implement-backlog-item 40 KB; its SKILL.md is 39688 of 40960 bytes (1272 free).
