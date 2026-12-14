---
about: "A description value with a colon followed by a space, left unquoted, fails the whole render with yaml_syntax"
saw:
  - .agentic-toolkit/catalog/stacks/lean.yaml
  - .agentic-toolkit/catalog/instructions/write-less-code.md
---

A stack's `description:` and an instruction's frontmatter `description:` are plain YAML scalars,
so `: ` inside one ends the key early. The failure is a hard `yaml_syntax` parse error ("mapping
value is not allowed in this context") that names the file and column, and it stops every
render that resolves the definition, including a default-stack render for every consumer.

`.agentic-toolkit/catalog/stacks/lean.yaml` therefore writes its description as a `|` block
scalar, and `.agentic-toolkit/catalog/instructions/write-less-code.md` words its description
without a colon. The render tests in `source/toolkit/internal/cli/tests/lean_stack_render_test.go`
catch the mistake because they parse the real catalog files; a definition no test renders would
carry it to consumers.
