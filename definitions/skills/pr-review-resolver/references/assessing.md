# Assessing review comments

Read by `pr-review-resolver` at Phase 2, with `references/findings.md`, before writing the report.

Every reviewed finding a user sees uses the shape `references/findings.md` prescribes, whoever
found it, so someone who has read one such list can read this one without relearning where the
location is or how to say "fix that one".

Each comment maps onto a block: the reviewer's handle on the `Found by:` line, the file and line
range as the location, the reviewer's own words as the quote, your explanation of what they are
flagging as the body, and your concrete approach as `Fix:`. Because these are somebody else's
claims rather than findings that arrived already validated, every block carries the
`Assessment:` line — `Valid concern`, `Partially valid`, `Not applicable` or `Already
addressed`, with why.

Severity is your judgement of the underlying concern, not the reviewer's tone: what must be
fixed is RED, what should be is AMBER, and a nit is GREEN. A comment you assess as `Not
applicable` still gets a block — the user needs to see it to disagree with you — and its
severity is the one the concern would carry if it held.

**Important considerations when analyzing:**
- Be honest in your assessment — don't rubber-stamp every comment as valid. Some automated reviewers
  produce false positives or flag things that are intentional design choices.
- When a comment is not valid, explain clearly why — the user needs to understand your reasoning
  to make a good decision, and you'll need to articulate this in the reply to the reviewer.
- When a comment is valid, think about the best fix — not just the quickest. Consider whether the
  reviewer's suggested change is the right approach or if there's a better alternative.
- Group related comments that touch the same concern — sometimes multiple comments are really about
  one underlying issue.
