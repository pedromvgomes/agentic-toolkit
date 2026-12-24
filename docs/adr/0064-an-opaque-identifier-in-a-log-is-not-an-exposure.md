# An opaque identifier in a log is not an exposure

Amends `docs/adr/0060-a-defense-is-proportionate-to-what-an-attacker-gains.md`, whose reviewers
downgrade and never suppress, for this one definition.

The security reviewer looks for personal data landing in logs, and nothing says what counts. Reviews
in consumer repositories kept reporting a logged user ID as a leak. Redacting it removes what makes a
log line traceable and protects nothing: the ID names nobody without the system that issued it.

## Decision

**The default stack carries a `log-identifiers` review note that defines what a log exposes.** An
opaque internal identifier does not count. Credentials, values that grant access to their holder,
contact details, identifiers that embed them, free text and whole objects that can carry them, and an
ID recorded beside a sensitive fact all do, at the severity their harm calls for.

This is not a claim that an ID is never personal data. One that can be linked to a person is
pseudonymous personal data under the GDPR, so retention of and access to the logs still matter. Those
are settled by how a system runs, not by a reviewer reading one log line.

## Considered options

- **File it at GREEN, as ADR 0060 does for a no-gain finding.** A no-gain argument depends on who can
  write a value, which a model misjudges, so it has to stay visible. This one depends only on what
  kind of value is logged, and a GREEN remark on every logged ID is the noise itself. Rejected.
- **Change the built-in security prompt.** It ships in the binary, so a repository with a stricter
  logging policy could not replace it. Rejected.

## Consequences

- A token mistaken for an opaque ID would go unreported. The note names access-granting values first
  for that reason.
- A repository that redacts IDs says so in a rule of its own, or replaces the note with a repo note
  named `log-identifiers`.
