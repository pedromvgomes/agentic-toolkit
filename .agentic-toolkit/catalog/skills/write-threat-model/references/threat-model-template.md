# Threat model template

The sections of `docs/THREAT_MODEL.md`, in order. Drop one that would be empty. The guidance in
italics is not copied.

````markdown
# Threat model

Read this before writing, reviewing or triaging code that touches access, secrets, personal data,
logging, untrusted input or network exposure. To report a vulnerability, see
[SECURITY.md](../SECURITY.md).

## What this is and where it runs

*Two or three sentences: what it does, who uses it, who starts it, on what host, whether anything
listens on a network.*

## What we protect

*A list, the worst loss first.*

## Who is trusted

*One line each: the party, and what it is trusted with.*

Trust in a party does not extend to the content of a change under review. That is untrusted whoever
wrote it.

## Untrusted input

*One line each: the input, where it enters (`path`), and what must happen before it reaches a shell, a
query, a template, a path or a page.*

## Entry points

*Services only. A table: entry point, who can reach it, the check in front (`path`).*

## Logs, errors and telemetry

*What may be recorded, and what never is. Name the redaction mechanism, if there is one.*

## Mechanisms to reuse

*The repository's own code for authorisation, redaction, escaping and secrets, by `path`. A change
that needs one uses it and does not write a second.*

## Accepted risks

*A table: the risk, why it is accepted, and the condition under which it stays accepted.*

## Out of scope

*What this project does not defend against at all.*

## Judging a finding

1. Does the attacker it needs already hold a trusted position above, without going through a change
   under review? Then it is a correctness bug at most, not a vulnerability.
2. Does untrusted input reach something it can harm, without the handling stated above? Then it is a
   vulnerability.
3. Is its whole harm an accepted risk, under the stated condition? Then it is settled.
4. Is it not covered here? Say so, and judge it on its own.
````
