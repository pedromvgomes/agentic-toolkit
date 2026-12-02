---
about: "A skill imported by URL is parsed with ParseForeignSkill: unmodelled frontmatter keys (including requires:) are kept verbatim for Claude and reported as dropped on Codex, and the declared name, not the source directory, names the rendered directory"
saw:
  - source/toolkit/internal/definitions/parser.go
  - source/toolkit/internal/resolver/resolver.go
  - source/toolkit/internal/adapters/claude/files.go
  - source/toolkit/internal/adapters/codex/files.go
---

Local skills are strict: an unknown key is an error and the name must equal the directory. A skill
resolved from a URL ref goes through `definitions.ParseForeignSkill` instead, via the `foreign` flag
`resolver.parseFromFS` takes, which only `resolveURL` sets for skills. Its modelled fields are
validated; every other top-level key lands in `Skill.Foreign`, in order. `requires:` there is the
author's own field (taste-skill and penpot-ai-kit list file paths) and is never resolved as a
`category/name` reference. The Claude `renderSkill` writes the foreign keys after the modelled ones;
the Codex adapter reports each as not rendered.

The declared `name:` wins for these skills: taste-skill's directory is `taste-skill` but it declares
`design-taste-frontend`, and its own Stop hook names `.claude/skills/design-taste-frontend/...`.

Established by rendering `stacks/web-development.yaml` for claude and codex against the real
repositories and reading the resulting trees.
