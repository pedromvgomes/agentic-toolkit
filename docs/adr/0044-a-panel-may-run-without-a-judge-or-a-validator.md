# A panel may run without a judge or a validator

Amends `docs/adr/0006-the-judge-decides-agtk-transmits.md` and
`docs/adr/0008-the-judge-returns-ids-agtk-carries-the-evidence.md` for a panel that has no judge.

ADR 0043 makes the built-in review one reviewer whose findings go straight to the **Fixer**. The
review manifest therefore has to be able to say that: a **Panel** with no **Judge**, and a panel
whose findings are not put to a **Validator** even where the review is posted.

## Decision

**The judge is optional.** Neither the manifest nor a panel has to declare one. A panel that
resolves none, its own or the manifest's, makes no judge run and plans none in its preview. Its
review is what its reviewers found, after suppression against the pull request's threads and
after validation where the panel validates. It reaches a verdict whenever a reviewer answers,
under the same partial rules as a judged review, and no judge outage can make it unavailable. It
has no list of what was done well.

**A judge-less panel folds overlapping findings that make the same claim.** Two runs describing
one defect quote it differently, so without a judge both would be posted as separate threads on
the same lines. `agtk` treats findings from different runs as one claim when they are on the same
path, their line ranges overlap (share at least one line), and their categories are equal once
surrounding whitespace is trimmed and case ignored, following overlap transitively. The category
matches whole, not by its axis: `security:authz` and `security:sql-injection` on one line are two
defects, and both are posted. Ranges
that only touch, one ending on the line before the other starts, name different code and stay
two claims. Findings from the same run never fold: one reviewer filing two findings on
overlapping lines meant two claims, and a claim never holds two findings one run reached, so a
chain stops where its next link would bring a run in twice rather than bridging two of that
run's findings through another run's. The survivor is the most severe finding of the claim,
then the more confident, then the one quoting more evidence, and it is kept whole,
**Fingerprint** included, so a thread already carrying it still suppresses it on the next
review. Its corroboration is the number of distinct runs that reached any finding in the claim.
A finding with no line is never folded, and a `security:prompt-injection` finding is never
folded away or into another.

**Validation is optional in a posting context.** `validate: true` validates in every
**Context**, and `validate: false` in none, pull requests included. A panel that leaves it unset
validates where the review posts and nowhere else, so only such a panel needs a
validator to post. A panel that opts out has asked for its reviewers' findings unchecked, which
is the review it gets.

**A posted review says its findings were not checked only when they should have been.** The
"These findings were not checked" banner appears when the panel asked for validation and no
validator answered. On a panel set to `validate: false` it would describe the review the panel
asked for as a gap. The JSON output carries `validates`, whether the panel asked, beside
`validated`, whether a validator answered, so a consumer tells the two apart.

**This amends ADR 0006 and ADR 0008 for a panel with no judge.** For such a panel the
deterministic fold, not a model, decides which findings the review reports, and `agtk` carries
every finding's path, line and quoted evidence from the reviewer that filed it, as ADR 0008
already does for the judge's survivors. Neither ADR changes for a panel that has a judge, and
`agtk` remains the only thing that talks to GitHub. A custom manifest that declares a judge and
a validator runs both.

## Considered options

- **Keep the judge required and make it a pass-through.** A run that reports what it was given
  costs a model call to do what Go does deterministically, and can still drop findings.
- **Post every reviewer's findings unfolded.** Two threads on the same lines for one defect is
  noise every reader and the fixer has to reconcile by hand.
- **Fold by fingerprint only.** Fingerprints match only identical quotes under an identical
  category, which is how instances of one reviewer agree, not how two different reviewers
  describe one defect.
- **Fold findings whose ranges only touch.** A finding ending on line 5 and one starting on line
  6 share no line of code, so folding them drops one on proximity alone, with nothing the two
  findings point at in common.
- **Suppress a whole claim when any of its findings matches a thread.** It would stop a folded-away
  finding coming back as a duplicate thread, but an answered thread would then hide a newer, more
  severe finding on overlapping lines under the same category, from the review and from the approval
  gate's severity floor alike.
- **Fold by category axis.** Treating findings as one claim when the part of their categories
  before the first `:` matches would fold two runs that file one defect under different
  sub-categories, but it also folds two different defects of one axis: `security:authz` and
  `security:sql-injection` on overlapping lines become one thread, and the other defect is
  silently lost.
- **Fold a run's own findings too.** One reviewer filing two findings on overlapping lines under
  one category has said they are two defects; folding them silently drops one, and no other run's
  agreement is evidence they were the same.
- **Make `validate: false` mean "unset" in a posting context.** A context overriding an explicit
  setting leaves a manifest author no way to say the findings are the review, and forces a
  validator on a panel that asked for none.

## Consequences

- The manifest's `judge` and `validator` fields are optional in the schema; a manifest is
  refused only when a panel that validates in a posting context resolves no validator.
- `explain` and `--dry-run` say when a panel runs no judge and when it does not validate.
- Approval reads a judge-less review's completeness the same way as a judged one's: every
  reviewer answering, and the pull request's threads readable.
- A folded finding can come back as a duplicate thread. On a judge-less panel of two runs, only the
  survivor's fingerprint is posted, and suppression matches fingerprints exactly, so a later review
  in which a run reports a folded-away finding again, without the finding that survived it, posts
  that finding as a new thread on lines a thread already covers. The harm is one visible duplicate
  a reader can answer; nothing is hidden. Recording the absorbed findings' fingerprints on the
  marker would close it, but that changes the marker format both `reviewpost` and `reviewapprove`
  read, and it is not done.
- Two runs that name one defect under different category strings, `correctness` and
  `correctness:nil` say, are posted as two threads on the same lines. A visible duplicate a
  reader can answer is preferred to folding by axis, which silently loses a distinct defect.
