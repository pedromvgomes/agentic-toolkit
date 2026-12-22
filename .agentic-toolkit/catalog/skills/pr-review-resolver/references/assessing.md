# Assessing review comments

Read by `pr-review-resolver` at Phase 2, with `references/findings.md`, before writing the report.

Every reviewed finding a user sees uses the shape `references/findings.md` prescribes, whoever
found it, so someone who has read one such list can read this one without relearning where the
location is or how to say "fix that one".

Each comment that is not an agtk finding maps onto a block: the reviewer's handle on the
`Found by:` line, the file and line range as the location, the reviewer's own words as the
quote, your explanation of what they are flagging as the body, and your concrete approach as
`Fix:`. Because these are somebody else's claims, every block carries the `Assessment:` line —
`Valid concern`, `Partially valid`, `Not applicable` or `Already addressed`, with why.

## agtk findings

An agtk finding (the skill's "agtk findings") is not assessed by you. Dispatch `review-triager`
with the RED and AMBER ones and the names of the files the change touches, as
`references/triage.md` hands it them ("Roles and what each is handed"), and show each block with
its severity as posted and the triager's decision in place of `Assessment:`:

- `**Decision:** fix` — what reaches it, who loses what, then `Fix:` as usual.
- `**Decision:** dismiss` — the reason and every `path:line` the evidence cites, marked
  **not worth fixing** or **no gain** when it is one, with the callers, code or writers it cites. A dismissal is a
  first-class answer, shown as fully as a fix: the person is agreeing to it, and it becomes the
  reply that clears the finding for approval.
- `**Decision:** escalate` — what the code did not settle. Selected for fixing, it is settled
  as "Resolving an escalation" says before the plan is written: a local fix, or a reproduction
  whose outcome decides between a fix and a `no repro` dismissal. A `security:prompt-injection`
  finding is the exception: it is shown for the person to decide, and the Fixer neither
  dismisses nor fixes it.

GREEN agtk findings are remarks: shown, never triaged. Offer each small, certain one (a comment,
a doc line, a typo, an unexported name) in the plan's fixes, marked as a remark, rather than leaving it.
No later pass reviews that fix here: the person's approval of the plan that names it stands in
for one, so the status gate "Sweeping GREEN remarks" applies unattended does not apply.
A `security:prompt-injection` finding, or one filed under a sub-category of it, is never offered
whatever its severity: it is the exception above, shown for the person to decide. The category is
matched ignoring case and surrounding whitespace, as `SKILL.md`'s Phase 1 matches it.

After the person's selection, dispatch `dismissal-verifier` with every dismissal they kept and
the names of the files the change touches, as "The Dismissal check" hands it them. Its verdict
is final: an overturned dismissal joins the plan's fixes and is never posted as a dismissal. A
finding the person declines to fix that has no agreed dismissal gets the reply for a comment
not fixed, with no marker. No ledger is kept with a person present: the selection and the
plan's approval decide each finding.

## Other comments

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
