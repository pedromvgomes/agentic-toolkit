# Review notes replace convention docs

Amended by `docs/adr/0050-a-stack-may-carry-review-notes.md` for where notes come from,
and by `docs/adr/0066-a-repository-states-its-rules-in-documents-a-review-reads-at-the-base.md` for the
documents a review is given beside its notes.

Amends `docs/adr/0007-untrusted-heads-are-closed-structurally.md` for the documents a review is
held against.

A repository's own review rules lived in the **Review manifest**'s `conventions:` list, with seven
documents read by default when the list was absent. Both halves were wrong for most repos. A
manifest is used whole, so a repo that only wanted to name its rules had to copy every panel and
reviewer of the built-in one, and then stopped receiving changes to them. The defaults were mostly
agent instructions: `CLAUDE.md` and `AGENTS.md` are rendered and gitignored in a repo `agtk`
manages, so they were absent at the base ref, and where a repo does commit them they describe how
an agent works — commits, plans, memory — which no diff can be checked against.

## Decision

**A repo's review rules are Review notes**, Markdown files in
`.agentic-toolkit/code-review/notes/`. They are independent of the manifest: a repo on the
built-in panels writes notes and nothing else.

**A note may scope itself and include documents.** Optional front matter names `paths:` globs —
the note reaches a review only when the change touches a matching path — and `include:` repo
paths whose bodies are injected beneath the note. A note without front matter applies to every
review. An include the base ref lacks is reported, as a named convention document was. The dry
run and the review record name the notes that applied.

**Notes and their includes are read at the origin base**, the base of the whole change, in every
pass. A narrowed pass's `--base` can be a commit on the branch itself, and a branch must not be
able to rewrite the notes its own fixes are judged against. The directory is fixed, inside the
**Toolkit namespace**, for the reason every path there is.

**Nothing is read by default.** A repo with no notes gets no repo section in its prompts. The
reviewer still reads the whole tree.

**A manifest that sets `conventions:` is refused**, with an error naming the notes directory and
`include:`.

## Considered options

- **A `review_notes:` key in the Entry manifest.** The entry manifest is read from the working tree
  or `--config`, so a branch could point its review at other notes, and its strict decoding means
  an older binary would refuse the key. Rejected.
- **Keep the non-agent defaults** (`CONTEXT.md`, `CONTRIBUTING.md`, `docs/ARCHITECTURE.md`,
  `docs/CODE_STANDARDS.md`) when there are no notes. A contributing guide is mostly process, and
  an implicit document is one nobody chose to review against. Rejected.
- **Ignore `conventions:` with a warning.** The repo's reviews would run with none of its rules,
  which is the silent failure the code already refuses for a missing named document. Rejected.
- **Read `conventions:` as one implicit note.** Two mechanisms for one thing. Rejected.
