# An entry may carry actions, and an imported skill keeps its own frontmatter

A stack entry is a string, and a skill imported by URL is rendered as a **Definition** agtk models
field by field. Both assumptions hold for a skill written for this toolkit and fail for one
written for something else. Two skills are the cases that decided this: taste-skill declares a
`Stop` hook in its frontmatter, and penpot-ai-kit's skills list `shared/…` files that sit at
their repository root, outside any skill's directory.

## Decision

**An entry may be a mapping.** In any per-category list an entry is either a string, as it is
now, or `{ref: <the string>, actions: [<action>...]}`. The only action is `copy`, with `from`
and `to`. `from` starts with `$SOURCE`, the root of the repository the `ref` points at at its
pinned commit; `to` starts with `$TARGET`, the directory the entry renders to on the platform
being rendered. `${SOURCE}` and `${TARGET}` are the same two names. No other name expands, `..`
and absolute paths are refused, and a copy never overwrites a file the entry already owns. They
are expanded by agtk and never read from the environment.

**The action set is closed.** A key that is not `copy` is a parse error, and so is an unknown
field on an action. `actions:` is accepted only on a category whose rendered form is a directory,
which today is skills. Render writes files from a pinned commit and nothing else, so a stack
cannot make it run code.

**A copied file is a companion file.** It is owned by the render, listed in a dry run, checked by
`agtk status` and removed when the entry stops listing it, exactly as the files a skill ships.

**A skill imported by URL is parsed leniently.** The modelled fields are validated and every other
top-level key is a **foreign key**, kept in order with its structure. The Claude adapter writes
foreign keys back unchanged, so Claude Code reads a skill's `hooks:` as its author wrote it. The
Codex adapter writes only the frontmatter it documents and reports each dropped key. The skill's
`requires:` is its author's field and is never resolved as a definition reference. A skill in the
consumer's own repository stays strict.

**A skill imported by URL renders under the name it declares.** Its directory in the source
repository is not part of its identity, since the author's own files may name the rendered path.
A skill in the consumer's own repository keeps the rule that its name equals its directory's.

## Considered options

**A `vendor:` list.** Rejected: the word claims a general concept, and the only thing it can do is
copy, which says nothing about where from or to.

**An implied root for `from` and `to`.** Rejected: `{from: shared, to: shared}` reads as the same
path twice. Each path names its root.

**Scripts as an action.** Rejected for now. `agtk render` runs unprompted in a session-start hook,
and a script action would let a stack pin become a code-execution grant. A later kind needs its own
decision, with the two roots as its environment and a consent step.

**Model every key the skills use.** Rejected: each upstream frontmatter change would break the
render until agtk caught up, and the fields mean nothing to agtk.

**Strip foreign keys.** Rejected: it drops taste-skill's hook on the one platform that runs it.

**A Codex hook for taste-skill's gate.** Rejected: Codex hooks are global to the project and not
scoped to a skill, so the gate would run on every stop, and Codex needs the user to trust it
first. The skill works on Codex without it.

**Copying the whole source repository.** Rejected: every imported skill would carry its repository's
evals, docs and scripts into each consumer.

## Consequences

- **Each skill carries its own copy.** penpot-ai-kit's `shared/` and `policies/`, about 145 KB,
  are copied into each of the three skills the Penpot stack ships.
- **A bump of a pin changes a copy only through the pin.** Nothing in a vendored skill is edited.
- **Imported skills keep their licence.** The Penpot stack credits penpot-ai-kit (CC-BY-4.0) in its
  description.
- **A foreign key can name behaviour agtk does not see.** taste-skill's hook runs a script from the
  pinned repository, under Claude Code, while the skill is active. Adopting a stack that imports it
  is adopting that code, which the stack's description says.
- **A skill imported by URL and a local skill can collide on the declared name,** and the ordinary
  last-wins overlay decides.
