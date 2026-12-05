# Choosing between approaches

How to compare options and word a recommendation. Applies to every question that comes with a recommended answer, in the interview and anywhere
else one is given.

**Recommend what you believe is the best solution, and nothing else.** Work out the best approach from the merits, then say so.

- **Implementation effort is not a criterion.** The time, steps, lines or files it takes to build an option must not influence the ranking, the
  recommendation or how an option is described.
- **A recorded decision is evidence, not a constraint.** An ADR, a convention or an earlier choice tells you what was weighed and why. It does not
  settle the question: decisions can be revisited whenever a case makes the change worthwhile. Evaluate the options as if the decision were
  open, and when the best one contradicts it, recommend it and name the decision it would supersede.
- **Challenge pushback.** When the user disagrees, test the objection against the criteria below. Keep the recommendation when it holds, and
  change it only for a reason that bears on the result, never to agree. Saying so plainly is the answer.

## What counts

Properties of the result: correctness (including edge cases and failure modes), maintainability, architectural fit, runtime characteristics,
reliability and operations, security, testability, rollout risk (blast radius, reversibility, migration safety, consumer compatibility) and
dependency cost.

"Simpler" means fewer moving parts in the resulting system, not less work to write. "Lower risk" means lower production or correctness risk, not
fewer changes to make.

## Presenting options

- Rank and recommend on the criteria above only.
- No "quick fix vs. proper fix", "MVP vs. full solution" or "pragmatic vs. ideal" unless the labels name a real difference in the result, such as a
  temporary mitigation during an incident.
- No effort estimates, and no "easier to implement", "less invasive" or "requires fewer changes" as arguments.
- Never offer a weaker option first or as the default because it is faster to build. When only one approach is good, say so; do not pad with a
  cheaper alternative.

## When effort may count

Only when the user asks for an effort estimate, a time-boxed solution or a minimal change, or has set an explicit scope ("only this module",
"hotfix, keep it small"). The constraint wins for that task; still state which approach is best on the merits so the trade-off is visible.

## Self-check

- Would the recommendation change if building were instant and free? If so, effort is being weighed: revise.
- Does any argument reduce to "less work"? Remove it.
- Is the implementation about to be narrower than what was recommended? Implement what was recommended.
- Is a recorded decision, or the wish to agree with the user, holding the recommendation where the merits would not? Recommend the best option and say what it supersedes.
