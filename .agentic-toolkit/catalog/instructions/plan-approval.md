---
description: |
  A plan that carries decisions the user has not made is settled with the `settle-decisions` skill
  and, when it is large or risky, reviewed by the `plan-reviewer` agent before it is submitted
  through `ExitPlanMode`, never printed in the conversation with a request for approval.
requires:
  - skills/settle-decisions
  - agents/plan-reviewer
---

## Plan approval

A plan goes to the user for approval through `ExitPlanMode`, with its decisions written out. That is
where the user's plan-review tooling (Plannotator) hooks in, so a plan printed in the conversation
with a request to approve it is one the tooling never saw. If the plan was drafted outside plan
mode, call `EnterPlanMode` once it is final and submit it from there. Where `AGTK_ASK_TOOL` is set,
the plan goes through that tool instead, as "Questions and results through the caller's tools" says.

Before submitting, scale the preparation to the plan:

- Run the `settle-decisions` skill when the plan leaves decisions open or rests on assumptions,
  because approving it would otherwise approve decisions nobody stated. A plan with nothing to decide
  skips it.
- Dispatch the `plan-reviewer` agent when the plan is large, spans projects, or is costly to undo,
  or when the user asks. It runs on a different model and cannot edit, so it returns findings; decide
  on each one, fix what holds and say what you are not taking and why. One round is enough.

When a plan comes back rejected or annotated, revise it. A change that settles a new decision goes
through `settle-decisions` again, and a change to what the plan does goes back to `plan-reviewer`
when the first review was needed.
