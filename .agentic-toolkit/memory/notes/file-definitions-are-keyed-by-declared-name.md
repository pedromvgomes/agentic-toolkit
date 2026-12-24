---
name: file-definitions-are-keyed-by-declared-name
kind: gotcha
description: For file-shaped categories, and skills fetched by URL, the definition's own `name:` field becomes the overlay key, not the name the manifest wrote, so overrides and requires can silently miss.
anchors:
  - path: source/toolkit/internal/resolver/resolver.go
    blob: d9e6b778a2cb
  - path: source/toolkit/internal/resolver/requires.go
    blob: 4697fbe8480b
  - path: source/toolkit/internal/definitions/parser.go
    blob: dbbbb95c2c8e
confidence: verified
---

The resolver keys the override overlay on the name the *parsed definition* reports, not on
the name the entry asked for: `Name: def.GetCommon().Name`
(`source/toolkit/internal/resolver/resolver.go:899`), and `merge` builds `defKey{Category, w.Name}` from
that (`resolver.go:543`).

Whether that equals the entry's name depends on how it is parsed
(`source/toolkit/internal/definitions/parser.go:180-183`):

- **Bundles (skill, agent)** (`isBundleCategory`, `resolver.go:981`) go through `ParseBundle` with
  `strictName=true`: a `name:` disagreeing with the directory name is a parse *error*. The exception is
  a skill entry given as a URL, which goes through `ParseForeignSkill` (`resolver.go:881-882`,
  `parser.go:94`): there the declared `name:` wins over the directory name.
- **File categories (rule, instruction, command, hook, mcp, setting, review note)** go through
  `ParseFile` with `strictName=false`: the file's `name:` field wins and the filename stem is only a
  fallback. `parseFromFS` does not even hand the entry name to `ParseFile` (`resolver.go:887`). A
  workflow's name is always its `id`.

So a manifest listing `rules: [style]` against a `style.md` whose frontmatter says
`name: house-style` produces a definition keyed `house-style`. Two consequences:

1. **Overrides silently stop overriding.** Last-wins is keyed on `(category, name)`, so a downstream
   stack listing `style` to shadow the upstream one collides with nothing when the two files declare
   different `name:` values. Both render, no `DiagOverride` is emitted (`resolver.go:545-572`), and the
   stack looks ignored.
2. **`requires:` double-checks for exactly this reason.** `pullOne` probes the overlay with the
   *guessed* key first, resolves, and then re-checks under the key the parsed definition reports; the
   comment in `source/toolkit/internal/resolver/requires.go` ("only a first guess at the key") names
   the cause.

The asymmetry is the part to remember: renaming a *bundle* by editing its frontmatter fails
loudly; renaming a *file definition* the same way changes its identity silently.
