# A repository states its rules in documents a review reads at the base

Amends `docs/adr/0045-review-notes-replace-convention-docs.md` for what a review is given besides its
notes, and `docs/adr/0060-a-defense-is-proportionate-to-what-an-attacker-gains.md` for a risk the owner
has accepted in writing.

Reviews assumed the worst about what they were not told. A logged user ID was reported as leaked
personal data in repository after repository, because nothing said what each one trusts, logs or
accepts. One note in the default stack cannot say it: the answer differs per repository.

## Decision

**Three documents state a repository's own rules**: `docs/THREAT_MODEL.md` (trust, logging, accepted
risks), `docs/ARCHITECTURE.md` (modules and invariants) and `DESIGN.md` (the visual design system). The
default stack ships what makes them work: one instruction telling a session when to read each, one review
note per document, and one skill that writes each. A repository adds only the documents, and one it lacks
changes nothing.

**`SECURITY.md` is not the threat model.** GitHub publishes a `SECURITY.md` in `.github/`, the root or
`docs/` as the policy for reporting a vulnerability, so the document for agents has another name.
`DESIGN.md` sits in the root because the format's own tools look for it there.

**A review is given the owner's Markdown documents beside the copy under review.** On a pull request they
are read at the head of the repository's default branch, asked of the remote. The author picks the merge
base, by where they branch, and the branch the pull request targets, which may be one of their own: rules
read at either could accept the very risk the change adds. A local review, which asks no remote, reads
its origin base. The documents are written
to a sibling directory that the prompt names, without the instruction files the copy withholds. A note
points at a document by path and the reviewer opens the base's copy. A branch cannot excuse itself by
editing the document it is judged against, which is what ADR 0045 requires of notes. The clause that has a
reviewer report instructions found in the material excepts that directory and nothing else, since a
document that puts a risk out of scope reads like such an instruction.

**A concern the base's threat model accepts is not filed.** ADR 0060 refused to let a review note declare
a finding no finding, because the reviewer would be judging who controls a value, unseen. Here the owner
made the judgement, in a merged document, with its condition. A concern outside that condition is filed.

**A trust, logging or risk decision is always the owner's.** The skill reads facts from the code and takes
every decision to `settle-decisions`. With nobody to answer it stops, because reviews go quiet on whatever
the document accepts.

**A dismissal rests on the default branch's threat model.** On the `pr` phase the checker reads it there
itself, so the check does not depend on what a review recorded, and refuses a dismissal that cites a
different copy.

## Considered options

- **A `log-identifiers` note in the default stack.** Settles one kind of finding for every repository,
  including one whose policy is to redact IDs. Rejected.
- **A `documents:` key in a note's front matter.** A note is decoded strictly, so an older agtk would
  refuse the default stack's notes and fail every review. Without the key, an older agtk names no base
  documents and the notes tell the reviewer to skip them. Rejected.
- **Inject the documents into every prompt.** Every reviewer, the validator and the judge would carry
  them whole, on changes they have no bearing on. Rejected.
- **Let the reviewer read the branch's copy and tell it to distrust edits.** A narrowed pass's diff does
  not show an edit an earlier commit made. Rejected.
- **Read the documents at the tip of the branch the pull request targets.** Its author can write that
  branch, and the review stands after the pull request is retargeted. Rejected.

## Consequences

- A document governs reviews once it has merged into the default branch, also for a pull request that
  targets another branch. The change that introduces it is reviewed without it.
- A wrong statement in a threat model quiets a real finding. The change that makes it is reviewed, and
  loosening a rule is itself a finding.
- The notes take effect with the agtk release that names the base documents.
