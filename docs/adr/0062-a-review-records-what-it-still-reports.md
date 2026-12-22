# A review records what it still reports, and the App resolves on that record

Amends `docs/adr/0052-the-app-resolves-the-threads-it-opened-on-evidence.md` for what counts as
evidence. Approval is unchanged.

ADR 0052 resolves a thread as fixed when a whole-change review of a later head no longer reports
the finding's fingerprint. A review does not say what it still reports. A finding whose thread is
open is withheld from the review, and the review marker lists only what was not withheld, so every
unfixed finding with an open thread is absent from it. Read as evidence, that absence would
resolve exactly the findings nobody fixed.

## Decision

**A posted review carries a second marker, the reported marker**, naming every finding the run
still reports, by fingerprint and severity, the withheld ones included. A finding the validator
disproved is not reported. The marker is left out whenever the run cannot vouch that the list is
whole: among others, when the caller named the panel, a reviewer's finding was refused, or a file
with a thread on it was not shown to the reviewers. A review without one is no evidence that anything was fixed, so every review posted before
this one resolves nothing.

**It is a marker of its own, not a field of the review marker.** The parser of the review marker
refuses a marker with a field it does not know, so a new field would make every released `agtk`,
the Relay's included, see no review at all.

**A thread the App resolved as fixed does not withhold its finding.** The App replies to the
thread, naming the head whose review no longer reports the finding, and then resolves it. A later
review that reports the finding again posts it again, in a new thread. A model that misses a
defect once is not proof it is gone, and a resolved thread that kept withholding it would hide it
for the rest of the pull request. Every other resolved thread withholds as before.

**A false-positive marking is evidence whoever with write access posted it**, by the same check
approval makes. This departs from ADR 0052's "evidence the fixer cannot supply": the fixer posts
that marking from an account with write access, and nothing on GitHub tells its reply from a
person's. The owner of the project chose this. What stands behind a fixer's marking is the
Dismissal check, a separate run that re-reads each dismissal, and not the App's command.

**A thread somebody reopened after the App resolved it as fixed is left for a person.**

## Considered options

**Count a marking only from an account other than the pull request's author.** GitHub vouches for
the author, so a fixer running as that account could not clear its own finding. Rejected by the
owner: on a pull request opened under their own account their own marking would not count either,
and each dismissal would stop the Factory.

**Have the fixer sign its replies.** Rejected: a fixer that forgot would pass as a person.

**Read `resolvedBy` instead of replying.** It does not say why the App resolved a thread, and
threads resolved as a false positive or as GREEN must keep withholding.

## Consequences

- A mistaken dismissal that the Dismissal check also passes is resolved with no person involved.
- A finding quoted differently by a later review has another fingerprint: its old thread is
  resolved as fixed and the finding is posted in a new one, which still blocks approval.
