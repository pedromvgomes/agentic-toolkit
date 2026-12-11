# A repo keeps its agentic content in one namespace

Supersedes `docs/adr/0047-the-toolkit-namespace-is-one-directory.md`.

A repo's agentic content was spread over paths of three kinds: the configuration in
`.agentic-toolkit/`, the repo's own definitions in a directory named by `root:` (default
`agentic/`), and the published definitions in another (`definitions/`, with `stacks/` beside it).
A reader could not tell from the tree which definitions a repo distributes and which it only uses,
and what the directories were called differed from repo to repo. `agentic-toolkit`'s own layout
(`agentic/` against `definitions/`) is the example: two names for two roles, neither saying which.

## Decision

**Everything agentic is in `.agentic-toolkit/`, at the same paths in every repo:**

```
.agentic-toolkit/
  manifest.yaml  lock.yaml
  repo.md          the repo's description, the `context:` file
  code-review/     the Review manifest and Review notes
  definitions/     the Definitions only this repo uses; `root:` defaults here
  catalog/         what the repo publishes: Definitions and Stacks
  memory/          the Memory store; `memory.root` defaults here
```

Each content path stays overridable in the Entry manifest. The defaults are what make the tree
legible without reading the manifest. `code-review/` is the exception: it is read at a git ref, so
its path is fixed and a branch cannot point it elsewhere (ADR 0045). It sits beside
`definitions/`, not inside it, because `root:` is overridable and a path under an overridable path
is overridable too.

**The catalog is the default root of every Stack.** A Stack's bare names resolve under
`.agentic-toolkit/catalog/<category>/`, and Stacks are published in `.agentic-toolkit/catalog/stacks/`.
A repo uses its own catalog by listing a local Stack, as any consumer lists one, so what it
publishes is not copied into what it uses.

**A remote reference may name the catalog with `#`.** `github.com/owner/repo.git#default.yaml` in
`stacks:` means `…/.agentic-toolkit/catalog/stacks/default.yaml`, and `#some-skill` in `skills:`
means `…/catalog/skills/some-skill`: the list the entry sits in gives the category directory, as it
does for a bare name. The expansion is fixed, never read from the remote repo's own manifest, so a
reference costs no fetch to interpret; a repo that moves its catalog is referenced by the full
path. The expansion happens before the pin is recorded, so the short and the long form are one pin.

**Whether the lockfile is committed is the repo's choice.** `agtk` reads `lock.yaml` from the working
tree and does not depend on it being tracked.

**The old layout is not read, and agtk says nothing about it.** The person moves `agentic/` to
`.agentic-toolkit/definitions/`, `.memory/` to `.agentic-toolkit/memory/`, and a root `definitions/` or
`stacks/` to `.agentic-toolkit/catalog/` by hand, as `docs/MIGRATION.md` lists. A repo that sets the
path itself is not asked to move. Detecting the old layout would be code that every repo needs once
and none needs again, so the breaking change is carried by the migration guide instead.

## Considered options

- **`catalog/` at the repo root.** Names agtk's concept in a repo that has no other use for the
  word, and in a repo that is not a toolkit it reads as something else. Rejected for the namespace.
- **`code-review/` inside `definitions/`.** Makes the review's fixed path depend on an overridable
  one. Rejected.
- **Keep committed content outside the namespace** (the premise of ADR 0047). It left the tree
  with the three kinds of path this decision removes, and the memory store alone would be the one
  agtk-owned directory outside it. Rejected.
- **Read `#` references through the remote manifest.** Correct for a repo that moves its catalog,
  at the price of a fetch to interpret every reference. Rejected.
