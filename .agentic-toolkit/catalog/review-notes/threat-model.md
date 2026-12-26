Applies when the "Base documents" folder named under "The code" below holds `docs/THREAT_MODEL.md`. When there is no such folder, or it lacks the file, skip this note and do not report the absence.

Read that copy before you judge anything touching access, secrets, personal data, logging, untrusted input or network exposure, and let it drive the review:

- Take who is trusted, which inputs are untrusted and what may be logged from it, not from your own assumptions about how such software is deployed.
- A change that breaks one of its rules is a finding: cite the rule.
- A concern whose whole harm is a risk it lists as accepted, under the conditions it states, is not filed. File it when the change widens the risk beyond those conditions, or when the harm reaches further than what was accepted.
- What it does not cover is judged as you would without it.

When the change edits `docs/THREAT_MODEL.md`, the edit is part of what you review and settles nothing about this change. A newly trusted party, a loosened logging rule or a newly accepted risk is a finding that names what it loosens, so the owner confirms it. One that gives whoever can cause it nothing beyond the access they already hold is AMBER, never RED, filed once for the gap and naming that access.
