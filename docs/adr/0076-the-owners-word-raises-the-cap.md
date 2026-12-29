# The owner's word raises the cap

Supersedes `docs/adr/0072-the-loop-asks-its-owner-for-more-passes.md`, and amends who runs the raise
under `docs/adr/0052-the-triage-pass-ceiling-is-ten-and-the-default-five.md`.

A cloud session gives its owner no terminal, so a command that asks for one cannot be run there. A
second way to raise the cap, by replying on the pull request, serves one phase and leaves the other
without any.

## Decision

**`agtk code-review loop raise` is the one way to raise a cap, in both phases, and it asks for no
terminal.** The owner runs it, or asks the agent to. An agent never runs it unasked: the skills say
so. It stays outside the pre-approved triage group, and ten passes stay the most a phase takes.

**The loop asks no question about its cap on the pull request.** A capped phase reports itself and
names the command.

## Considered options

- **Keep the terminal check beside an Owner question.** Two ways to do one thing, and the `local`
  phase has only the one a cloud session cannot use. Rejected.

## Consequences

- A session that raises its own cap unasked is stopped by nothing but its instructions, its
  permission mode and the ceiling. The cost of that is a few extra review passes, and the raise is
  recorded in the ledger.
- An unattended run that reaches its cap stays capped until somebody asks for the raise.
