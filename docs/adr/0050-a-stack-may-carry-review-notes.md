# A stack may carry review notes

Amends `docs/adr/0045-review-notes-replace-convention-docs.md` for where notes come from.

A repo's review rules were its own notes and nothing else. The rules every repo on `agtk` should be
held to — the git, comment and footer rules the default stack renders into `CLAUDE.md` — could not
reach a review: that file is rendered and gitignored, so it is absent at the base ref, and the
review runs on a copy of the reviewed tree written from git, which holds no rendered output. A
repo could only copy them into its own notes, and then carry the copy.

## Decision

**A Stack may list Review notes**, as Definitions of their own category. A note has the front matter
of a repo note (`paths:`, `include:`), and its `include:` names Definitions of the same Stack, such
as an instruction, not repo paths. The rule a Stack renders into `CLAUDE.md` and the rule a review
holds a change to are then one file.

**The Stacks that apply are those the Entry manifest names at the origin base.** The review reads
the manifest and every local Stack file it reaches from git at that ref, as it reads a note, so a
branch cannot change which Stacks apply. Local Stacks are read the same way, content included, so a
repo that publishes notes in its own catalog is reviewed against them without a copy.

**Remote Stack content is read at the origin base's pins, from the machine's source cache.** The
review reads the lockfile from git at the origin base, as it reads the manifest, so a branch that
edits a committed lockfile cannot choose which commit of a Stack's publisher its own review's notes
come from. Only a base that commits no lockfile falls back to the one on the machine, as `render`
reads it; a lockfile the base commits but that does not parse, or that the review's view of the
base withholds, fails the review rather than falling back. A review makes no network call and
resolves no ref live. A pin the lockfile lacks, or content the cache lacks, is an error that names
what is missing and where it is supplied, and it fails the whole review: a review that dropped the
Stack's notes would hold a change to fewer rules without saying so.

That leaves three limits, accepted. A base whose committed lockfile does not parse, has an
unsupported version or lacks a pin blocks every review against that base, the review of its own
repair included, since that review reads the base's lockfile too; the repair lands at the base
outside the review, and the error says so rather than naming `agtk sync` on the branch, which writes
a lockfile the review never reads. The base's pin must be in the machine's source cache, and the
review never fetches it, so a change that bumps a pinned ref cannot be reviewed against the base's
rules until the base's pin is cached; syncing the branch caches the branch's pins instead. The
review skills, `panel-code-review` and `review-pull-request`, cache the base's pins before they
review, running `agtk fetch` in a temporary worktree of the origin base, so it reads the lockfile
the base commits and nothing the branch wrote. A person running `agtk code-review` directly caches
them with `agtk fetch` on a checkout of the base. A repo that keeps its lockfile out of git is
reviewed at the machine's pins, which the branch's checkout controls; committing the lockfile is what
closes that.

**Stack notes are read before the repo's own, in name order. A repo note of the same name replaces
a Stack note**, as a local Definition replaces a Stack's. There is no exclusion list: a repo that
disagrees with a rule writes its own note of that name.

**A repo's own Definitions may not be notes.** They are read from the working tree, which a branch
controls, so a note there would let a branch rewrite the rules it is judged against. A note under
the repo's `definitions/` is refused, with the path notes belong in: `.agentic-toolkit/code-review/notes/`.

## Considered options

- **A `review_notes:` list in the Entry manifest.** Rejected by ADR 0045 and still: the manifest is
  read from the working tree, so a branch could point its review at other notes.
- **Commit the rendered notes, or the lockfile with the note bodies embedded.** Reads everything from
  git and needs no cache, but puts rendered output in every repo's history, or makes a stack bump a
  diff in a file nobody reviews. Rejected.
- **Read the pins from the machine's working-tree lockfile.** Reads what `render` reads and needs
  nothing from git, but on a checked-out branch that file is the branch's, so a branch could repoint
  a pin at another commit of the Stack's publisher and choose which of its rules the review applies.
  Rejected; it is the fallback only for a base that commits no lockfile.
- **Read stack content live at review time.** Gives a review the stack as it is now rather than as
  the repo last synced it, and makes the review depend on the network. Rejected.
- **Exclude a Stack note by name in the manifest.** A second config surface for what replacing a
  note already does, and a typo in it excludes nothing. Rejected.
