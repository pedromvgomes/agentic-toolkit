---
description: Read the repository's threat model, architecture and design documents before the work each one governs, and change them only through the skill that writes them.
---

## The repository's own documents

A repository may carry these. Read one before the work it governs, whether you are writing the
change, reviewing it or triaging a finding on it, and follow it over your own assumptions:

| Document | Read it before work that touches | Written by |
|---|---|---|
| `docs/THREAT_MODEL.md` | access, secrets, personal data, logging, untrusted input, network exposure | `write-threat-model` |
| `docs/ARCHITECTURE.md` | a module boundary, a dependency between modules, a new component | `write-architecture` |
| `DESIGN.md` | anything a user sees: layout, styling, components, interface text | `write-design` |

- One that does not exist changes nothing: carry on, and do not create it unasked.
- Where one does not cover the case, say so rather than assume.
- A change never excuses itself: a risk it adds to the accepted list, or a rule it loosens, counts
  only once merged.
- When your change makes a statement in one untrue, update it in the same change, through its skill.
- `SECURITY.md` tells people how to report a vulnerability. It is not the threat model.
