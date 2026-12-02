---
description: |
  Before submitting any plan for user approval, the agent runs the `settle-decisions` skill, has
  the resulting plan reviewed by the `plan-reviewer` agent on fable, and submits it, with all
  decisions made explicit, through `ExitPlanMode` — never as a plan printed in the conversation
  with a request for approval.
requires:
  - skills/settle-decisions
  - agents/plan-reviewer
---

## Plan approval workflow

Every plan that goes to the user for approval passes three steps first, in this order, whatever
produced it — plan mode, a planning command, or a skill that plans before it changes anything.

1. **Settle its decisions.** Run the `settle-decisions` skill on the plan. A plan whose decisions
   were never settled still carries decisions nobody stated, and approving it approves those
   unseen.
2. **Have it reviewed.** Dispatch the `plan-reviewer` agent with the plan as it stands after the
   interview, decide on each finding, fix what holds and say what you are not taking and why. The
   reviewer runs on a different model from the one that wrote the plan and cannot edit, so what
   comes back is findings, not a plan that arrives already approved.
3. **Submit it through `ExitPlanMode`,** with every decision the interview settled written out.
   `ExitPlanMode` is where the user's own plan-review tooling is hooked in — a tool such as
   Plannotator runs on it and nowhere else — so a plan printed in the conversation followed by a
   request to approve it is one that tooling never saw. When the plan was drafted outside plan
   mode, call `EnterPlanMode` only once it is final, after the review, and submit it from there.

When the plan comes back rejected or annotated, revise it: a change that settles a new decision
goes through `settle-decisions`, and a change to what the plan does goes back to `plan-reviewer`,
before it is submitted again.
