---
name: write-threat-model
description: |
  Create or update a repository's `docs/THREAT_MODEL.md`, the document agents read before writing or reviewing code that touches
  security: what is protected, who is trusted, which inputs are not, what may be logged and which risks are accepted. Reads the
  code for the facts and settles every trust, logging and risk decision with the user. Also creates the root `SECURITY.md`,
  which tells people how to report a vulnerability. Trigger on "write a threat model", "update the threat model", "add a
  SECURITY.md", "document our trust boundaries", "accept this risk", "stop flagging this in reviews".
requires:
  - skills/settle-decisions
---

# Write the threat model

Two files with two readers:

| File | Reader | Source |
|---|---|---|
| `docs/THREAT_MODEL.md` | agents writing, reviewing and triaging code | the code, and the user's decisions |
| `SECURITY.md`, in the root | people reporting a vulnerability | a template |

They stay apart because GitHub publishes a `SECURITY.md` in `.github/`, the root or `docs/` as the
repository's reporting policy.

## The rule that decides everything else

**A fact is read from the code. A decision is the user's.**

- **Fact**: an entry point, a stored field, a credential in scope, a check that runs. State it with
  the `path` that shows it, without asking.
- **Decision**: who is trusted, what may be logged, which risk is accepted, what is out of scope. Put
  each to the user through `settle-decisions`, with your recommendation and what follows from it.
  This holds for an update as for a new document.

An ADR or a document already in the repository that states the decision has settled it: cite it and do
not ask again. Code that merely behaves a certain way has settled nothing; ask whether it is meant.

Reviews stop raising whatever this document accepts, so a risk nobody accepted must never read as one.
When a question cannot be put to anybody, or gets no answer, stop and report it. Do not write the
decision, and do not write a guess marked as open.

## 1 — Read what exists

Look for `docs/THREAT_MODEL.md`, a threat model under another name or place (`THREAT_MODEL.md`,
`SECURITY_MODEL.md`, a section of `SECURITY.md`), `SECURITY.md` in `.github/`, the root and `docs/`,
the ADRs, and `docs/ARCHITECTURE.md`. A threat model found elsewhere is the starting text: propose
moving it, and leave a link where it was.

For an update, read only what the change or the request touches, and change only those statements.

## 2 — Read the code for the facts

- **What it is and where it runs**: a service, a CLI, a library, a job; who starts it, on what host.
- **Entry points**: routes, commands, webhooks, queues, files and variables read, CI triggers. For each,
  who can reach it and the check that stands in front.
- **What is worth protecting**: credentials, personal data, money, the ability to publish or deploy.
- **Outputs that leave**: logs, telemetry, error messages, artifacts, calls to other hosts.
- **Mechanisms in place**: authentication, authorisation, redaction, escaping. Name the one a new
  change should reuse.

A vulnerability you find on the way is not an accepted risk and does not go in the document, which may
be public. Tell the user, apart from the document.

## 3 — Settle the decisions

Build the list from the facts, then take it to `settle-decisions`. Skip what does not arise here:

- Which party is trusted, and with what: operators, maintainers, tenants, CI, other services.
- Which input is untrusted even though it arrives by a trusted channel, such as a pull request title
  in a CI variable.
- What logs may hold. Recommend that opaque internal IDs may be logged, and that credentials, session
  and reset tokens, contact details and whole request or user objects never are.
- Each risk the code already runs: accept it, with its reason and the conditions under which it stays
  accepted, or fix it. A fix is work for the user to schedule, not a line here.
- What is out of scope altogether.

## 4 — Write it

One or two pages: every agent whose work touches security reads all of it. Use the sections in
`references/threat-model-template.md`, in order, dropping any that would be empty.

- State a rule so that a reviewer can decide a finding by it: who, what, under which condition.
- Give every accepted risk its reason and its condition. "Accepted" alone covers more than was meant.
- State what holds, not how it came to.

Then check it against the code once more: open every `path` it cites and confirm the statement beside
it. A wrong statement here misleads every later review.

## 5 — `SECURITY.md`

If one exists in `.github/`, the root or `docs/`, keep it. Offer only to add the link to the threat
model.

Otherwise write it in the root from `references/security-policy-template.md`. Reporting goes through
GitHub's private vulnerability reporting, so first read the repository's visibility:

```bash
gh api 'repos/{owner}/{repo}' --jq .visibility
```

- **Private or internal**: write the file and go no further. Do not check whether reporting is on, and
  do not ask.
- **Public**: check that the button the file points to exists.

  ```bash
  gh api 'repos/{owner}/{repo}/private-vulnerability-reporting' --jq .enabled
  ```

  When it prints `false`, ask the user whether to turn it on, and only on a yes run
  `gh api -X PUT 'repos/{owner}/{repo}/private-vulnerability-reporting'`. On a no, ask for another
  contact and write that instead. When the check cannot run, say so and give the settings path:
  Settings, then Advanced Security, then Private vulnerability reporting.

Do not promise a response time the user did not give. Leave the sentence out.

## 6 — Report

Name the files written, each decision and who settled it, and anything found that needs a fix. The
document governs reviews once it is on the base branch, not before.
