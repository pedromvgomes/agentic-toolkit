---
name: schemagen-documents-only-hand-named-types
kind: gotcha
description: schemagen discovers no top-level types; each one is a hand-written reflect.TypeOf call, so a new manifest struct documents as nothing and errors as nothing.
anchors:
  - path: source/toolkit/internal/schemadoc/schemadoc.go
    blob: 3df9833b7cea
  - path: source/toolkit/internal/schemadoc/schemadoc_test.go
    blob: a203a6555538
confidence: verified
---

There is no package walk and no registry. Every documented top-level struct is an explicit
`reflect.TypeOf(...)` call someone wrote in
`source/toolkit/internal/schemadoc/schemadoc.go` — `defs.Common{}` at `:242`, and in `renderConfig`
(`:258`) `stk.Stack{}` through `lock.ResolvedSource{}` (`:281-447`) — plus one `categoryDoc` entry per
definitions category (`categories` at `:58`). `source/toolkit/tools/schemagen/main.go` is only a
wrapper around `schemadoc.Generate()`.

Nested sub-structs *are* found automatically: `collectSubStructs`/`walkSubStructs`
(`schemadoc.go:574`, `:582`) recurse — but only from a type already named in a call site above.

Failure mode: a wholly new top-level manifest struct produces zero docs and zero errors.
`TestCommittedSchemaDocsMatchTheStructs` (`schemadoc_test.go:18`) does fail when a committed
`docs/SCHEMA.md` or `docs/CONFIG-SCHEMA.md` is out of step with the generator (run `make generate`),
but both sides of that comparison lack a type nobody named, so it stays green.

Second trap, in `fieldDocFor` (`schemadoc.go:533`): a field with neither `omitempty` nor an
`agtkdoc` tag is documented as **required** (`if !omitempty && desc == ""`). Forgetting the tag on
an optional field silently publishes it as mandatory. The rest of the tag vocabulary: `yaml:"-"`
skips the field, an anonymous embedded struct is flattened into the parent's field list
(`docForType`, `:552`), and a `required;` prefix on `agtkdoc` forces required regardless of
`omitempty` (`parseAgtkdoc`, `:714`).
