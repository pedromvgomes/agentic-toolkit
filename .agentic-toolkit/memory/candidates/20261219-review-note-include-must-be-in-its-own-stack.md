---
about: "A stack's review note may include only an instruction or rule that the same stack lists; one listed by a stack it extends fails sync"
saw:
  - source/toolkit/internal/resolver/notes.go
  - .agentic-toolkit/catalog/stacks/lean.yaml
---

`loadStackNotes` in `source/toolkit/internal/resolver/notes.go` fills a note's `include:` from
the entries of the stack that lists the note, never from a stack it extends. Listing the
`proportionate-defenses` review note in `default.yaml` while its instruction lived in
`lean.yaml` (which `default.yaml` extends) failed `agtk sync` with "the stack lists no
instruction named ...". The note therefore sits in `lean.yaml` beside its instruction. Review
notes of extended stacks are still read by a review: the resolver walks every `extends:`.
