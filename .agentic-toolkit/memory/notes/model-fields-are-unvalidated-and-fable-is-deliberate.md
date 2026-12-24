---
name: model-fields-are-unvalidated-and-fable-is-deliberate
kind: gotcha
description: "The model shorthand list in agtkdoc is documentation, not an enum — nothing validates it, and plan-reviewer's `model: fable` is a deliberate choice a review has already misfiled as a defect."
anchors:
  - path: source/toolkit/internal/definitions/types.go
    blob: b9ae47818350
  - path: source/toolkit/internal/adapters/claude/files.go
    blob: d7d197676866
  - path: .agentic-toolkit/catalog/agents/plan-reviewer/AGENT.md
    blob: 0c2edf16e5c3
  - path: docs/FEATURE-FLOW.md
    blob: e9c8764359bc
  - path: source/toolkit/internal/cli/tests/feature_flow_stack_render_test.go
    blob: ff1a604590f0
confidence: verified
---

`Agent.Model` (`source/toolkit/internal/definitions/types.go:206`) is a plain `string` whose `agtkdoc` tag
names the shorthands. Nothing checks a value against them: the renderer passes `a.Model`
straight into the frontmatter (`source/toolkit/internal/adapters/claude/files.go:143`). The other
`Model string` fields in `types.go` (`:281`, `:321`, `:362`) are plain strings too.

A list that reads like an enum and is not one invites the conclusion that a value absent from
it is a defect, and a review of this repository drew exactly that conclusion, filing
`model: fable` as a RED. The tag now names `fable` and says outright "Not validated: an
unknown value is rendered as written", for that reason.

`.agentic-toolkit/catalog/agents/plan-reviewer/AGENT.md:6` sets `model: fable`. This is intentional:
`docs/FEATURE-FLOW.md:82` records it in the per-role model table, beside the planning commands on opus
(`:81`), so the plan is drafted on one model and handed to a reviewer running on another (`:151`).
`source/toolkit/internal/cli/tests/feature_flow_stack_render_test.go:576` asserts on the literal string
`model: fable` in the rendered agent file, so changing it fails a test rather than silently collapsing
the two-model split.
