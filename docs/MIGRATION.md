# Migrating from v1 to v2 (stack model)

The v2 schema collapses the previous "consumer config" + "preset" pair
into a single concept — the **stack manifest**. This doc covers the
mechanical translation from v1.

If you have an existing `.agentic-toolkit.yaml` that uses `source:`,
`externals:`, or `presets:`, you'll see a parser error like:

```
.agentic-toolkit.yaml: legacy_config: "source" is a v1 schema field;
this is a stack manifest (v2). See docs/MIGRATION.md to upgrade.
```

## What changed

| v1 (consumer config + preset) | v2 (stack) |
|-------------------------------|------------|
| `.agentic-toolkit.yaml` with `source:` + `externals:` + `presets:` | `.agentic-toolkit.yaml` is itself a stack manifest with `extends:` and per-category lists |
| Presets live at `definitions/presets/*.yaml` in the primary source | Stacks live at `stacks/*.yaml` at any repo root |
| `presets:` resolves names against the primary source only | `extends:` accepts URLs from any repo |
| Definitions can only be referenced through a preset | Definitions can be listed directly in the consumer file |
| Definitions must live under `definitions/<plural>/<name>...` | Default `root` is `definitions`; override per stack file or use `./path` entries to live anywhere |
| Lockfile schema version: 1 | Lockfile schema version: 2 |

## Translation

### Single-preset consumer

**v1:**
```yaml
source: github.com/pedromvgomes/agentic-toolkit@main
presets:
  - default
```

**v2:**
```yaml
extends:
  - github.com/pedromvgomes/agentic-toolkit.git/stacks/default.yaml@main
```

Note the `.git/` boundary in the URL — it is required for v2.

### Stacked presets

**v1:**
```yaml
source: github.com/pedromvgomes/agentic-toolkit@main
presets:
  - default
  - bare-repos
```

**v2:**
```yaml
extends:
  - github.com/pedromvgomes/agentic-toolkit.git/stacks/default.yaml@main
  - github.com/pedromvgomes/agentic-toolkit.git/stacks/bare-repos.yaml@main
```

### Externals + custom preset

**v1:**
```yaml
source: github.com/pedromvgomes/agentic-toolkit@main
externals:
  - github.com/anthropics/skills@main
presets:
  - default
  - my-extras   # a preset you committed to agentic-toolkit
```

**v2** — if `my-extras` was just a thin bundle of external definitions,
you no longer need a preset at all. Inline the entries directly:

```yaml
extends:
  - github.com/pedromvgomes/agentic-toolkit.git/stacks/default.yaml@main

skills:
  - github.com/anthropics/skills.git/skills/skill-creator@main

# (or whatever my-extras contained)
```

The `externals:` field is gone — every external is identified by its
full URL at the point of use.

## Lockfile

Regenerate after migrating the config:

```bash
rm .agentic-toolkit.lock.yaml
agtk lock
```

Or, equivalently, run `agtk sync` and let it lock + fetch + render in
one go.

## Layout-free local definitions

In v1 your local definitions had to live under
`definitions/<plural>/<name>...`. v2 lifts that requirement: use a
`./path` entry to point at any folder in your repo, or set `root:` to
move the convention root somewhere else.

```yaml
# v2 — definitions in any folder
skills:
  - ./team-skills/code-style
  - ./misc/perf-helpers/profiler
```

```yaml
# v2 — convention root moved
root: ./agentic
skills:
  - foo   # → ./agentic/skills/foo/SKILL.md
```

## Other notes

- `platforms:` is back as a v2 field, with different semantics: a
  top-level list of rendering targets (e.g. `codex`), each rendered by
  its own adapter from the same definitions. Omit it and only Claude
  Code renders, same as every stack today. This is distinct from a
  single definition's own `platforms:` field, which narrows which
  targets *that definition* applies to, not which targets the stack
  renders for.
- The `agtk init --source` flag is now `agtk init --stacks`.
- A new `agtk sync` command runs `lock` (if stale) + `fetch` + `render`
  in one step, suitable for the everyday `pull-and-update` workflow.

## Migrating to the entry-manifest split

`.agentic-toolkit.yaml` is no longer a stack manifest — it is an **entry
manifest**, a distinct type with its own shape (see [ADR
0016](adr/0016-the-entry-manifest-is-its-own-type-not-a-stack.md)). This
does not bump the lockfile schema version or change `.agentic-toolkit.lock.yaml`;
it only changes what the entry-point file itself may contain. A `stacks/*.yaml`
file you publish for others to import is unaffected — that's still a stack, and
still uses `extends:` and per-category lists exactly as described above.

If your `.agentic-toolkit.yaml` uses `extends:`, rename it to `stacks:`:

**Before:**
```yaml
extends:
  - github.com/pedromvgomes/agentic-toolkit.git/stacks/default.yaml@main
```

**After:**
```yaml
stacks:
  - github.com/pedromvgomes/agentic-toolkit.git/stacks/default.yaml@main
```

If your `.agentic-toolkit.yaml` also had per-category lists (`skills:`,
`instructions:`, `rules:`, etc.) naming your own definitions directly, move
that content to files under `<root>/<category>/` instead — the entry
manifest no longer accepts per-category lists, so a bare name or path can no
longer be listed there:

**Before:**
```yaml
extends:
  - github.com/pedromvgomes/agentic-toolkit.git/stacks/default.yaml@main
skills:
  - ./internal-skills/code-review-style
rules:
  - ./internal-rules/no-experimental-apis.md
```

**After:**
```yaml
stacks:
  - github.com/pedromvgomes/agentic-toolkit.git/stacks/default.yaml@main
```

with the definitions themselves moved to:

```
agentic/skills/code-review-style/SKILL.md
agentic/rules/no-experimental-apis.md
```

`root` (default `"agentic"`) is where this convention scanning looks; set it
explicitly if your definitions already live under a different folder rather
than moving them:

```yaml
root: ./internal-toolkit
stacks:
  - github.com/pedromvgomes/agentic-toolkit.git/stacks/default.yaml@main
```

If you'd rather keep a handful of externally-sourced definitions that don't
belong to a published stack, name them in a small local stack and compose it
under `stacks:` — see [Recipe 3 in
CONSUMER-GUIDE.md](CONSUMER-GUIDE.md#recipe-3--add-specific-definitions-from-another-repo).

In the entry manifest, `memory:` and `platforms:` need no change — they keep
the same shape. Both are repo properties — where the memory store lives,
which platforms to render — and are accepted only in `.agentic-toolkit.yaml`.
A `stacks/*.yaml` file setting either is refused; move the field to your
entry manifest instead.

`agtk init` scaffolds the new shape (`stacks:`, no per-category lists, a
comment pointing at convention scanning) — re-run it against a fresh file if
you want a template to copy fields from, rather than editing your existing
one from memory.

## Moving into the Toolkit namespace

The entry manifest is `.agentic-toolkit/manifest.yaml` and its lockfile
`.agentic-toolkit/lock.yaml`, inside the **Toolkit namespace** beside the
configuration of agtk's other parts (see [ADR
0047](adr/0047-the-toolkit-namespace-is-one-directory.md)). agtk does not read `.agentic-toolkit.yaml` or `.agentic-toolkit.lock.yaml` at
the repository root.

From the repository root:

```bash
mkdir -p .agentic-toolkit
git mv .agentic-toolkit.yaml .agentic-toolkit/manifest.yaml
git mv .agentic-toolkit.lock.yaml .agentic-toolkit/lock.yaml
```

Use `mv` instead of `git mv` for a file git does not track, such as a
gitignored lockfile, and move its ignore rule with it
(`/.agentic-toolkit.lock.yaml` becomes `/.agentic-toolkit/lock.yaml`). If
both exist, merge anything the root-level file has that the namespace's lacks,
then `git rm` the root-level one. The
`.gitignore` block for rendered output names the manifest in its comment
only, so it needs no change to keep working.

Nothing inside the manifest changes. Every path it names — `root:`,
`context:`, `memory.root`, a local `./path` under `stacks:`,
`bump.catalog` — stays relative to the repository root, the directory that
holds `.agentic-toolkit/`, so your definitions under `agentic/` and your
memory store under `.memory/` stay where they are. A stack file reached
through `stacks:` still resolves its own refs from its own location.

A manifest named with `--config` outside any `.agentic-toolkit/` directory
is not affected by the move, whatever it is called. Its
paths resolve from its own directory, and its lockfile is named after it:
`ci.yaml` locks to `ci.lock.yaml` beside it.

### Version skew

Make the move and update agtk together. An agtk older than the namespace
looks for `.agentic-toolkit.yaml`, finds none in a moved repo, and behaves
as it does in a repo with no entry manifest: commands that need one fail,
and the memory commands fall back to the default store location. An older
`agtk cloud init --render` skips a moved checkout without a word, since it
finds no manifest at the path it knows; the checkout is simply left
unrendered until the agtk it runs is updated.

## Moving the content into the Toolkit namespace

The repo's own definitions, the memory store and a published catalog live
inside `.agentic-toolkit/` too, at paths every repo shares (see [ADR
0049](adr/0049-a-repo-keeps-its-agentic-content-in-one-namespace.md)):

| Before | After |
|---|---|
| `agentic/` (the entry manifest's `root:`) | `.agentic-toolkit/definitions/` |
| `.memory/` (`.agents/memory/` in older stores) | `.agentic-toolkit/memory/` |
| `definitions/` (a published catalog) | `.agentic-toolkit/catalog/` |
| `stacks/` (shareable stacks) | `.agentic-toolkit/catalog/stacks/` |
| `definitions/SCHEMA.md`, `definitions/CONFIG-SCHEMA.md` | `docs/SCHEMA.md`, `docs/CONFIG-SCHEMA.md` |
| the `context:` file, wherever it was | `.agentic-toolkit/repo.md` by default |

A stack's `root:` defaults to `.agentic-toolkit/catalog`, so a stack with no
`root:` resolves its bare names there. A stack that sets `root:` keeps
resolving them where it says, and so does an entry manifest that sets
`root:`, `memory.root`, `context:` or `bump.catalog`: only a path left at its
default moves. `bump.catalog` stays opt-in. A `context:` left unset is fine
when `.agentic-toolkit/repo.md` is absent; an explicit `context:` naming a
file that does not exist is an error.

### What agtk reads

The old locations are no longer read. `agentic/` and `.memory/` are read only
when the manifest sets `root:` or `memory.root` to them, a root `definitions/`
only through `bump.catalog` or a stack's own `root:`, and a root `stacks/` is
not read as the catalog's stacks. Left in place, they read as an empty
definitions directory and an empty memory store, and a bare name resolves to
nothing.

A stack fetched from a remote repository moves with that repository's catalog:
write the stack file's new path in the reference
(`.../stacks/<name>.yaml@ref` becomes
`.../.agentic-toolkit/catalog/stacks/<name>.yaml@ref`), at a ref published in
the new layout.

### The commands

From the repository root, for each directory that exists:

```bash
mkdir -p .agentic-toolkit
git mv agentic .agentic-toolkit/definitions
git mv .memory .agentic-toolkit/memory
git mv definitions .agentic-toolkit/catalog
mkdir -p docs
git mv .agentic-toolkit/catalog/SCHEMA.md docs/SCHEMA.md
git mv .agentic-toolkit/catalog/CONFIG-SCHEMA.md docs/CONFIG-SCHEMA.md
git mv stacks .agentic-toolkit/catalog/stacks
```

The last three apply only to a repo that publishes a catalog; the schema docs
are generated, so `make generate` in this repo rewrites them where they now
belong. Move the catalog before the stacks, which land inside it. Then update
every path of your own that named the old ones: an `extends:` or `stacks:`
entry such as `./stacks/default.yaml`, a link in a document, a `paths:` glob
in a review note, a `.gitignore` rule or a CI step.

A path git does not track needs a plain `mv` rather than `git mv`. That is
the case for a memory store whose `candidates/` hold notes the curator staged
and nobody committed: `git mv .memory …` refuses, or moves only the tracked
part. Use `mv .memory .agentic-toolkit/memory` there.

If the working tree already holds both (a new `.agentic-toolkit/memory/` made
by a newer agtk and an old `.memory/` with candidates in it), copy what the
old directory has that the new one lacks, with `mv` for an untracked file and
`git mv` for a tracked one, and remove the emptied old directory.

### Version skew

Make the move and update agtk together. An agtk older than the namespace
looks for `.agentic-toolkit.yaml`, finds none in a moved repo, and behaves
as it does in a repo with no entry manifest: commands that need one fail,
and the memory commands fall back to the default store location. An older
`agtk cloud init --render` skips a moved checkout without a word, since it
finds no manifest at the path it knows; the checkout is simply left
unrendered until the agtk it runs is updated.

## Moving the content into the Toolkit namespace

The repo's own definitions, the memory store and a published catalog live
inside `.agentic-toolkit/` too, at paths every repo shares (see [ADR
0049](adr/0049-a-repo-keeps-its-agentic-content-in-one-namespace.md)):

| Before | After |
|---|---|
| `agentic/` (the entry manifest's `root:`) | `.agentic-toolkit/definitions/` |
| `.memory/` (`.agents/memory/` in older stores) | `.agentic-toolkit/memory/` |
| `definitions/` (a published catalog) | `.agentic-toolkit/catalog/` |
| `stacks/` (shareable stacks) | `.agentic-toolkit/catalog/stacks/` |
| `definitions/SCHEMA.md`, `definitions/CONFIG-SCHEMA.md` | `docs/SCHEMA.md`, `docs/CONFIG-SCHEMA.md` |
| the `context:` file, wherever it was | `.agentic-toolkit/repo.md` by default |

A stack's `root:` defaults to `.agentic-toolkit/catalog`, so a stack with no
`root:` resolves its bare names there. A stack that sets `root:` keeps
resolving them where it says, and so does an entry manifest that sets
`root:`, `memory.root`, `context:` or `bump.catalog`: only a path left at its
default moves. `bump.catalog` stays opt-in. A `context:` left unset is fine
when `.agentic-toolkit/repo.md` is absent; an explicit `context:` naming a
file that does not exist is an error.

### What agtk reads

The old locations are no longer read. `agentic/` and `.memory/` are read only
when the manifest sets `root:` or `memory.root` to them, a root `definitions/`
only through `bump.catalog` or a stack's own `root:`, and a root `stacks/` is
not read as the catalog's stacks. Left in place, they read as an empty
definitions directory and an empty memory store, and a bare name resolves to
nothing.

A stack fetched from a remote repository moves with that repository's catalog:
write the stack file's new path in the reference
(`.../stacks/<name>.yaml@ref` becomes
`.../.agentic-toolkit/catalog/stacks/<name>.yaml@ref`), at a ref published in
the new layout.

### The commands

From the repository root, for each directory that exists:

```bash
mkdir -p .agentic-toolkit
git mv agentic .agentic-toolkit/definitions
git mv .memory .agentic-toolkit/memory
git mv definitions .agentic-toolkit/catalog
mkdir -p docs
git mv .agentic-toolkit/catalog/SCHEMA.md docs/SCHEMA.md
git mv .agentic-toolkit/catalog/CONFIG-SCHEMA.md docs/CONFIG-SCHEMA.md
git mv stacks .agentic-toolkit/catalog/stacks
```

The last three apply only to a repo that publishes a catalog; the schema docs
are generated, so `make generate` in this repo rewrites them where they now
belong. Move the catalog before the stacks, which land inside it. Then update
every path of your own that named the old ones: an `extends:` or `stacks:`
entry such as `./stacks/default.yaml`, a link in a document, a `paths:` glob
in a review note, a `.gitignore` rule or a CI step.

A path git does not track needs a plain `mv` rather than `git mv`. That is
the case for a memory store whose `candidates/` hold notes the curator staged
and nobody committed: `git mv .memory …` refuses, or moves only the tracked
part. Use `mv .memory .agentic-toolkit/memory` there.

If the working tree already holds both (a new `.agentic-toolkit/memory/` made
by a newer agtk and an old `.memory/` with candidates in it), merge by hand.
Copy what the old directory has that the new one lacks, with
`mv` for an untracked file and `git mv` for a tracked one, and remove the
emptied old directory.

### Version skew

Update agtk before you bump a pin to a release with the new layout, and before
anyone moves a repo. An older agtk looks for the memory store at `.memory/`,
finds nothing there on the moved layout, and reads an empty store: the
session hooks report no notes and a curator run starts from nothing. An older
agtk also resolves a stack's bare names under `definitions/`, which a moved
catalog no longer has. Every machine and CI job that renders the repo needs
the new agtk first.
