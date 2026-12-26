# A finding that yields nothing is judged by its gap, not by the way to reach it

Amends `docs/adr/0060-a-defense-is-proportionate-to-what-an-attacker-gains.md`, which bound a no-gain
dismissal to `harm` `none` and never downgraded a finding at an always-guarded sink.

A finding can describe a real failure at a sensitive sink and still give whoever causes it nothing they
do not already have. It was filed at the severity its harm called for, up to RED, and could not be
dismissed as no gain because its `harm` is `security`. It was escalated, reproduced and fixed. The
fix was a guard, the next pass found gaps in the guard, and the loop spent its passes on a scenario
that gained nobody anything.

## Decision

**It is AMBER, never RED.** When the access that writing the input takes covers what the failure yields, on
the same axis, a reviewer files the finding at AMBER, names that access, and asks whether the gap itself is
worth closing. A failure that also exposes, corrupts and executes nothing, and is not silent, stays GREEN.

**Triage judges the original gap.** It asks whether the gap is worth closing where it starts. When one
small change removes it, that change is the fix. A check, a refusal or a mechanism around the gap is
not. Otherwise the gap is known and stays: `no_gain: true`, with `gap_because` saying why.

**A gap that stays ends there.** The dismissal lands no commit, so it starts no further pass. The Dismissal check
re-reads it, and the report and the finding's thread name it for the owner.

**RED is for a gain.** A person without the access gets in, a secret leaks, or another person's credentials
are used.

The checker takes a no-gain dismissal with `harm` `none` or `security`, and refuses one without
`gap_because`. `harm` keeps its absolute meaning. The evidence still has to come from a file the change
did not write, and a prompt-injection finding is still never dismissed.

## Considered options

**File it at GREEN.** Rejected: a GREEN remark is not triaged, so nobody would judge the gap.

**Allow any `harm`.** Rejected: lost data and a silent failure hurt people who did not write the input.

## Consequences

- ADR 0060 rejected a no-gain dismissal at any harm because a model misjudges who controls a value. The
  guards left against that are the cited line outside the change, the Dismissal check and the thread, which
  only a person resolves.
- The reviewer prompts and the checker ship in the binary. The notes, the agents and the contract reach a
  consumer on its next render. An older `agtk` refuses a no-gain dismissal with `harm` `security`.
