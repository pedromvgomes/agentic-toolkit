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

The cap stops a phase's reviews only: the Dismissal check, the replies and the owner's account
still follow it (`docs/adr/0061-a-capped-phase-still-finishes-its-replies.md`).

## Decision

**A phase takes five passes by default and ten at most.** `agtk code-review loop begin` creates
a ledger with a cap of five when `--max` is not given; `--max` sets it anywhere from 1 to 10, and
a value outside that range is refused.

**A phase that already has a ledger keeps its cap until the owner raises it with
`agtk code-review loop raise --phase <phase> --max N`.** The command raises the stored cap to N,
never lowers it, and reports the raise as `max_raised_from`; a value equal to or below the stored
cap changes nothing and says so. The phase's next step is read from the stored cap, so a phase
that ended `capped` reads `review` once its cap is raised past the passes it has taken. `begin`
refuses a `--max` above an existing phase's cap, asking for the owner without naming a command
the session could run, and accepts one equal to or below it without changing anything.

**The raise is a person's decision, so it is a command outside the pre-approved triage group.**
`Bash(agtk code-review triage *)` runs without a prompt, and the Fixer that runs it reads
untrusted thread and finding text, so a raise reachable inside that group is one a session can
take unseen (ADR 0051). `loop raise` is a `code-review` subcommand, like `accept`, and no default
allow rule matches it, so running it raises a permission prompt. The loops pass `--max` through
from their own arguments only to create a phase, and on `capped` report it and ask the owner to
run `loop raise`. Like an acceptance, the stored cap is trust-based: a session that can write the
ledger file can change it without the command.

## Considered options

**Raise the default to ten as well.** Every loop, on every change, would be allowed twice the
passes, and a change that is not converging would spend twice as much before saying so, without
anyone having asked for it. Rejected: the default stays five, and the extra passes are spent only
when someone chooses to spend them.

**Let `begin --max` raise an existing phase's cap.** One call would both raise the cap and open
the next pass. Rejected: `begin` is inside the pre-approved triage group, so the Fixer, steered by
the text it triages, could raise its own cap without a prompt.

**Leave `--max` unbounded.** A person raising the cap could then let a loop that never converges
run without end, each pass a full review and triage. Rejected: ten is room for a change that is
close, and a change that needs more is one to stop and look at.

## Consequences

- An existing ledger keeps the cap stored in it until the owner runs `loop raise`.
- A loop given a `--max` above an existing phase's cap stops at `begin`'s refusal or at `capped`
  and waits for the owner, rather than raising the cap itself.
- The cap holds against `begin` on a readable ledger and on a lost one. A session that can
  delete or edit the ledger file, or switch branch name, starts a phase with any cap up to ten:
  the same trust limit ADR 0051 states for an acceptance.
- `begin` replacing a lost ledger, which a history rewrite is enough to cause, caps the new
  ledger at the default five whatever `--max` it was given, and reports a larger `--max` as
  clamped rather than refusing it; the owner then raises the cap with `loop raise`.
