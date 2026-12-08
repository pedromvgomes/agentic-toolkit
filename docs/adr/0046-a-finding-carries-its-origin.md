# A finding carries its origin

Amends the **Deferral** rule (a deferral is never of a RED finding) and
`docs/adr/0037-reviewers-attack-and-the-validator-carries-the-burden-of-proof.md`'s **Finding**.

A reviewer reads the whole tree, so it reports defects the change only sits beside as well as the
ones it made. Both reached the **Fixer** the same way, and a RED that predates the branch had to be
fixed in it, however far the fix lay from what the change is about. The reviewer was asked to say
which kind a finding was, in prose nothing downstream could read.

## Decision

**Every Finding carries an Origin**: `introduced` or `preexisting`, a required field of the
reviewer's answer. A finding is pre-existing when the same input already failed the same way at
the base, and introduced when the defect, or the path that reaches it, does not exist there.

**Origin is judged against the origin base**, the base of the whole change, never a narrowed
pass's range. `agtk code-review --origin-base <ref>` names it, defaulting to `--base`. A pull
request review uses its merge base. The local fix loop passes its phase's base on every later pass.
Without this, a pass that reviews only fix commits would call the rest of the branch pre-existing.

**Uncertainty resolves to introduced.** A missing or invalid value decodes as `introduced`, and a
merge of findings — corroboration, the judge's, a judge-less fold — is introduced if any of its
findings is. A mislabel can therefore only make the Fixer fix something it could have deferred,
never let a regression the change made be deferred.

**A pre-existing RED may be deferred.** The other rules of a Deferral are unchanged: the Fixer
decides it, it names an open issue, it goes through the **Dismissal check**, and its thread keeps
waiting for a person. An introduced RED is never deferred. The checker refuses a RED deferral
whose finding is not pre-existing.

**Origin is not part of the Fingerprint**, which stays path, category and quoted code, and it
changes no posting, placement or approval rule. It is shown beside the severity wherever a finding
is shown, including the posted comment's heading, which is how the pull-request phase's triage
learns it.

## Considered options

- **A boolean `preexisting`.** Severity and confidence are enums so that no value falls off the
  ladder; origin follows them. Rejected.
- **Post pre-existing findings without a thread, so they never block.** The Fixer could then never
  answer one, and a real defect beside the change would be reported and left. Rejected for a
  Deferral that names an issue.
- **Let `agtk` compute the merge base with the default branch.** Wrong for a stacked branch, whose
  base is another branch. Rejected for an explicit ref.
