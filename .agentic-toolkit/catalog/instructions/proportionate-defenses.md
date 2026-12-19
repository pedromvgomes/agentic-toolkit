---
description: Add a guard only where someone could gain from the input it stops, and fix a finding with the mechanism the repository already has for its concern, never by removing the behaviour.
---

## Proportionate defenses

Before adding validation, sanitising or a defensive guard, or fixing a security finding, answer
two questions:

1. **Impact.** What is the concrete worst case if this value is hostile? A wrong link, bad
   formatting or a clean crash is acceptable. Exposed data, a leaked secret, privilege gained or
   code executed is not.
2. **Gain.** Who can set this value, and what does the failure give them that they do not
   already have? If setting it needs access equal to or greater than what the failure yields,
   on the same axis (the same tenant, user, host and credential scope), the guard adds nothing.

Trust depends on who writes a value, not on how it arrives. An env var or config the operator
sets is trusted. A PR title, branch name, event payload field, webhook body, upload, fork
checkout, or artifact or cache from an untrusted workflow is not, even inside CI. Anything that
runs with secrets or a write token is a boundary. If you cannot tell who writes a value, treat
it as untrusted.

- Guard only real boundaries. Internal calls, operator config and trusted tool output need no
  re-validation.
- Safe idioms cost nothing and are always used: parameterised queries, argv arrays, framework
  escaping.
- Always guarded, whatever the estimate: authorisation, secrets in logs or output, untrusted data
  reaching a shell, query, eval, template or path, outbound URLs, deserialisation, archive
  extraction, redirects, fetched-then-run code, tenant isolation.
- No code for cosmetic cases or attacks that yield nothing. No defensive try/catch, fallback
  defaults or redundant checks around internal logic: let it fail loudly. None of this cuts what
  "Write the least code" says never to cut.
- State the exploit and its impact in one sentence before writing a guard. If you cannot, or it
  needs the access it would grant, do not write it.

Fixing a review finding:

- Find how the repository already handles the concern (redaction, escaping, authorisation, error
  wrapping) and route the fix through it, before writing anything new.
- Removing or disabling the behaviour a finding is about is not a fix. Unless the task asked for
  it, raise it with the person.
- A finding you will not fix is dismissed with the evidence the review flow asks for, not by
  saying it does not matter.
