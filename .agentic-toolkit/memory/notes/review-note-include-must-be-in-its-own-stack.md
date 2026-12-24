---
name: review-note-include-must-be-in-its-own-stack
kind: gotcha
description: A stack's review note may include only an instruction or rule that same stack lists; one listed by a stack it extends fails the resolve, so a note must sit beside what it includes.
anchors:
  - path: source/toolkit/internal/resolver/resolver.go
    blob: d9e6b778a2cb
  - path: source/toolkit/internal/resolver/notes.go
    blob: f0ac2030f07e
  - path: .agentic-toolkit/catalog/stacks/lean.yaml
    blob: 95041eee60c5
confidence: verified
---

`resolveNoteIncludes` (`source/toolkit/internal/resolver/resolver.go:495`) fills a note's `include:`
only from the entries of the stack that lists the note, and otherwise fails with "the stack lists no
instruction named ..." (`:507`). Both the render path (`:468`) and the review path
(`source/toolkit/internal/resolver/notes.go:82`) go through it.

The restriction is deliberate (`resolver.go:490-494`): resolving against the overlay's winner or an
extended stack would let a branch shadow the included definition and so rewrite the rule its own
review holds it to.

So the `proportionate-defenses` note sits in `lean.yaml` beside its instruction
(`.agentic-toolkit/catalog/stacks/lean.yaml:10-12`), not in the default stack that extends it. A
review still sees it, since `extends:` is walked for notes (`notes.go:17-18`).
