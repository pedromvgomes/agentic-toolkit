# The triage pass ceiling is ten and the default five

Amends the pass cap of `docs/adr/0043-the-fixer-triages-findings-and-the-reviewer-is-one-run-per-provider.md`,
which it does not supersede: the roles, the ledger and the Dismissal check stand as that record
settles them.

Each review phase stops at a cap on its passes. A change that keeps needing passes is not
converging, and spending more on it hides that rather than fixing it, so the cap is a stop, not a
budget. A cap of five that is also the most `--max` accepts leaves no room for the owner of a
change who has read the loop's report and judges that a few more passes are worth paying for:
the phase ends `capped`, and the only way on is to discard the ledger and lose its record. A
ledger also keeps the cap it was created with, so a capped phase cannot be given more passes
even when a higher one is allowed.

## Decision

**A phase takes five passes by default and ten at most.** `agtk code-review triage begin` creates
a ledger with a cap of five when `--max` is not given; `--max` sets it anywhere from 1 to 10, and
a value outside that range is refused.

**`--max` given to `begin` on a phase that already has a ledger raises its cap, never lowers
it.** A raise is reported in `begin`'s output as `max_raised_from`. `begin` without `--max`
leaves the stored cap as it is, so a loop resumed with its defaults never changes a cap a person
set. The phase's next step is read from the stored cap, so a phase that ended `capped` reads
`review` once its cap is raised past the passes it has taken.

**The raise is a person's decision.** The loops pass `--max` through from their own arguments and
never raise it to get past a cap they reached.

## Considered options

**Raise the default to ten as well.** Every loop, on every change, would be allowed twice the
passes, and a change that is not converging would spend twice as much before saying so, without
anyone having asked for it. Rejected: the default stays five, and the extra passes are spent only
when someone chooses to spend them.

**Leave `--max` unbounded.** A person raising the cap could then let a loop that never converges
run without end, each pass a full review and triage. Rejected: ten is room for a change that is
close, and a change that needs more is one to stop and look at.

## Consequences

- An existing ledger keeps the cap stored in it until `begin --max N` raises it.
- A raise and a lowered `--max` look alike on the command line; only the raise changes the ledger,
  and `max_raised_from` is how a reader tells them apart.
