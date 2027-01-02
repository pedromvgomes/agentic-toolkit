# Consumer guide

How to wire up a project to consume agentic-toolkit definitions (skills, rules,
instructions, agents, commands, hooks, MCP, settings) and have them rendered
into your editor's native layout (Claude Code today; Cursor, Copilot, OpenCode
on the roadmap).

For the canonical schema reference, see
[`SCHEMA.md`](SCHEMA.md) (definition catalog) and
[`CONFIG-SCHEMA.md`](CONFIG-SCHEMA.md) (entry
manifest + stack + lockfile). This guide is the practical companion — it
explains *how to think about* the model, not just *what fields exist*.

## TL;DR

A consumer repo opts in by committing **two files in `.agentic-toolkit/`**,
the **Toolkit namespace** at the repo root:

- `.agentic-toolkit/manifest.yaml` — the **entry manifest**: hand-edited.
- `.agentic-toolkit/lock.yaml` — pinned record of every git source the
  resolver fetched. Resolver-written; **commit it**.

The rest of what `agtk` reads and a repo commits sits beside them, at the same
paths in every repo, and each path can be overridden in the entry manifest:

```
.agentic-toolkit/
  manifest.yaml  lock.yaml
  repo.md          the repo's description, the `context:` file
  code-review/     the review manifest and review notes (a fixed path)
  definitions/     the definitions only this repo uses; `root:` defaults here
  catalog/         what the repo publishes: definitions, and stacks in stacks/
  memory/          the memory store; `memory.root` defaults here
```

Every path the entry manifest names is relative to the repo root, the
directory holding `.agentic-toolkit/`, not to `.agentic-toolkit/` itself. See
**Toolkit namespace** in [`CONTEXT.md`](../CONTEXT.md) for which a given
file is. The older locations (`agentic/`, `.memory/`, a root `definitions/`
or `stacks/`) are not read; see [MIGRATION.md](MIGRATION.md).

The entry manifest composes one or more shared **stacks** (`stacks:`) and
finds the rest of your own content by convention: anything you drop under
`<root>/<category>/` (default `root` is `.agentic-toolkit/definitions`) renders without being
named in the manifest. A stack — the shareable unit published at
`.agentic-toolkit/catalog/stacks/*.yaml` in any repo, including this one — is a different, related
shape: it uses `extends:` to layer other stacks and lists definitions by
name per category, because a stack is meant to be imported into many repos
rather than scanned out of one repo's tree.

## Entry manifest fields

```yaml
# .agentic-toolkit/manifest.yaml
description: optional, only meaningful if this file is ever imported as a stack
root: .agentic-toolkit/definitions  # convention root for your own content; default shown
context: ./CONTEXT.md        # optional, one file describing this repo to tooling;
                              # default .agentic-toolkit/repo.md, which may be absent

stacks:                       # imported stacks — applied in declared order, later wins
  - github.com/owner/repo.git/.agentic-toolkit/catalog/stacks/default.yaml@ref
  - ./internal/team-stack.yaml

platforms:                    # optional, defaults to [claude]
  - claude
  - codex

memory:                        # optional, defaults shown
  root: .agentic-toolkit/memory

bump:                          # optional, default shown
  cooldown_days: 7
  catalog: source/catalog      # optional, no default

merge:                         # optional, no default
  ceiling: low                 # low or medium
  review_app: my-review-app
```

| Field | Required | Meaning |
|-------|----------|---------|
| `description` | no | One-line summary, read only if this file is itself imported as a stack. |
| `root` | no | Convention root under which your own content is scanned by category directory. Default: `.agentic-toolkit/definitions`. |
| `context` | no | Path to one file of free-form repo description, surfaced to tooling that needs to describe the consumer. Default: `.agentic-toolkit/repo.md`; an absent default is fine, an explicit path that does not exist is an error. |
| `stacks` | no | Shared stacks to compose into this entry manifest. Each entry is a URL (with `.git/` boundary or the `repo.git#name` catalog form) or a local `./path`. Bare names not allowed. |
| `platforms` | no | Rendering targets. Defaults to `[claude]`. See **Rendering targets** below. |
| `memory` | no | Where the repo-resident memory store lives and which agent curates it. See **Memory store** below. |
| `bump` | no | Dependency-bump settings. See **Bump cooldown** below. |
| `merge` | no | Settings that rate this repo's pull requests. See **Rating a pull request's risk** below. |

There is no per-category list (`skills:`, `instructions:`, …) here — content
you own is found by convention scanning instead.

## Convention scanning

Your own skills, instructions, rules, agents, commands, hooks, MCP servers
settings and workflows live under `<root>/<category>/` (default `root` is `.agentic-toolkit/definitions`),
one directory per category: `.agentic-toolkit/definitions/skills/`, `…/instructions/`,
`…/rules/`, `…/agents/`, `…/commands/`, `…/hooks/`,
`…/mcp/`, `…/settings/`, `…/workflows/`. Drop a bundle there and it renders — you
never name it in `.agentic-toolkit/manifest.yaml`.

This repo's own entry manifest is a worked example:
[`.agentic-toolkit/manifest.yaml`](../.agentic-toolkit/manifest.yaml) composes shared stacks
under `stacks:`, and
[`.agentic-toolkit/definitions/instructions/agentic-toolkit-repo.md`](../.agentic-toolkit/definitions/instructions/agentic-toolkit-repo.md)
renders because it sits under `.agentic-toolkit/definitions/instructions/`, without being listed
anywhere.

The `using-agentic-toolkit` skill
(`.agentic-toolkit/catalog/skills/using-agentic-toolkit/`) covers the same ground —
adding local definitions, importing definitions from other repos, authoring
local stacks — packaged for an agent working inside a consumer repo to
consult inline rather than for a human reading this guide.

## Stack fields

A stack — a file at `.agentic-toolkit/catalog/stacks/*.yaml` in any repo, meant to be shared through
an entry manifest's `stacks:` or another stack's `extends:` — keeps the
per-category-list shape:

```yaml
# .agentic-toolkit/catalog/stacks/my-team.yaml (or any stack file)
description: optional, shown by tooling when this stack is imported
root: ./definitions          # optional; default for bare-name lookups is .agentic-toolkit/catalog

extends:                     # imported stacks — applied in declared order, later wins
  - github.com/owner/repo.git/.agentic-toolkit/catalog/stacks/default.yaml@ref
  - ./internal/team-stack.yaml

skills:                      # add definitions on top
  - settle-decisions         # bare → resolved under <root>/skills/settle-decisions/SKILL.md
  - ./local-skills/foo       # path → relative to this stack file's directory
  - github.com/owner/repo.git/.agentic-toolkit/catalog/skills/baz@ref   # external URL
agents:    [...]
rules:     [...]
instructions: [...]
commands:  [...]
hooks:     [...]
mcp:       [...]
settings:  [...]
workflows: [...]
review-notes: [...]          # rules a code review holds every repo composing this stack to
```

| Field | Required | Meaning |
|-------|----------|---------|
| `description` | no | One-line summary shown by tooling when this stack is imported. |
| `root` | no | Convention root for bare-name lookups, relative to the stack file's repo root. Default: `.agentic-toolkit/catalog`. |
| `extends` | no | Other stacks to layer under this one. Each entry is a URL (with `.git/` boundary or the `repo.git#name` catalog form) or a local `./path`. Bare names not allowed. |
| `skills` / `agents` / `rules` / `instructions` / `commands` / `hooks` / `mcp` / `settings` / `workflows` / `review-notes` | no | Per-category definition lists. Each entry is a URL, a local path, or a bare name. `review-notes` are read by a code review and rendered by no adapter; see [Review notes](#review-notes). |

## Per-entry resolution

Entries in a stack's `extends:` and per-category lists, and in an entry
manifest's `stacks:`, are strings the parser disambiguates by shape:

- **External URL** — contains `.git/` as the boundary between repo URL
  and in-repo path. Optional `@<ref>` selects a git ref: a branch, a tag
  or a full commit SHA (see [Refs and pins](#refs-and-pins)). The resolver
  fetches the repo and locates the bundle/file at the in-repo path.
  Example: `github.com/owner/repo.git/.agentic-toolkit/catalog/skills/foo@main`.
- **Catalog reference** — `owner/repo.git#<name>[@<ref>]`, a short form of
  the URL above for a repository that publishes a catalog. `#` expands to
  `<repo>.git/.agentic-toolkit/catalog/<category dir>/<name>`, where the
  category directory comes from the list the entry sits in. The expansion
  is fixed; it is never read from the remote manifest. `@<ref>` stays
  last, and the short and long forms share one stack identifier and one
  lockfile pin. Example, in a stack's `skills:` list:
  `github.com/owner/repo.git#foo@main`, which means the `skills/foo` line
  above; in `extends:` or `stacks:`, `github.com/owner/repo.git#default.yaml@main`
  reads `stacks/default.yaml`. `#` is read as the catalog mark only in an
  entry that is neither a local path nor a long form with `.git/` before
  the `#`; those two take a `#` as part of the path. Anywhere else `#` is
  accepted only after a repo URL ending in `.git`.
- **Local path** — starts with `./` or `/`. Resolved relative to the
  directory holding the file itself. Example: in a stack at
  `repo/.agentic-toolkit/catalog/stacks/team.yaml`, `./shared/foo` →
  `repo/.agentic-toolkit/catalog/stacks/shared/foo`.
- **Bare name** — anything else. Only valid in a stack's per-category
  lists, resolved under `<root>/<plural>/<name>...` in the stack file's
  source FS. The default `root` is `.agentic-toolkit/catalog`; override per stack file.
  A bare name — and the name half of a `requires:` entry — cannot contain
  `#` or end in `.git`: those shapes are read as repository references, so
  `c#-helper`, `lang/c#.md` and `foo.git` are refused rather than looked up
  under the root. A stack's list reaches a definition with such a name by
  a `./path`; a `requires:` entry has no path form, so the definition has
  to be renamed.

Bare names are not permitted in `extends:` or in `stacks:` — every entry
there must be either a URL or a `./path`. An entry manifest has no
per-category lists to resolve a bare name against; its own content is
found by convention scanning instead (see above).

### Entry actions

A skill from another repository sometimes depends on files that repository keeps outside the
skill's own directory: its references name `shared/…`, which resolves from the repo root there and
from the skill's own directory once it is rendered. An entry in a per-category list may therefore
be a mapping, with the same string under `ref:` and a list of **actions**:

```yaml
skills:
  - ref: github.com/penpot/penpot-ai-kit.git/skills/penpot-build-screen@v0.7.0
    actions:
      - copy: { from: $SOURCE/shared,   to: $TARGET/shared }
      - copy: { from: $SOURCE/policies, to: $TARGET/policies }
```

- **`$SOURCE`** is the root of the repository `ref` points at, at the commit the lockfile pins.
  **`$TARGET`** is the directory the entry renders to: `.claude/skills/<name>/` on `claude` and
  `.agents/skills/<name>/` on `codex`.
- **Only `copy` exists.** `from` must start with `$SOURCE/` and `to` with `$TARGET/` (`${SOURCE}`
  and `${TARGET}` are the same names). No other `$NAME` is expanded, and `..` or an absolute path
  is refused. agtk expands these itself; they are not read from the environment, and are not the
  `${VAR}` an MCP definition passes to the server.
- **A copy never overwrites** a file the skill ships or another action placed.
- **Only an entry that renders to a directory takes `actions:`**, which today means a skill.
- A copied file is owned by the render like any other, so `agtk status` sees it and a render that
  no longer lists it removes it.

A string entry stays a string; `actions:` is for the importer who knows what the skill needs.
Never alter a vendored skill's own files: bumping its pin is then the only change.

### Frontmatter agtk does not model

A skill imported by URL is parsed leniently. Its modelled fields are validated, and every other
top-level key is a **foreign key**: `claude` renders it back unchanged, so a skill's own `hooks:`
still runs under Claude Code, and `codex` writes only the frontmatter it documents and reports
each key it dropped. Its `requires:` is the author's own field and is never resolved as a
definition reference. A skill imported by URL also renders under the name it declares, which need
not match its directory in the source repo (a skill whose own hook names its path depends on
that). A skill in your own repo is strict as ever: an unknown key is an error, and its name must
equal its directory's.

## Override semantics

`extends:` (and an entry manifest's `stacks:`) is processed depth-first,
post-order:

1. The deepest imports are resolved first.
2. Each imported stack's per-category entries are layered into the
   accumulating overlay.
3. The importing file's own entries — a stack's per-category lists, or an
   entry manifest's convention-scanned content — apply *after* its
   extends/stacks, so the importer always wins on `(category, name)`
   collisions.
4. Among siblings, later entries override earlier ones.

The entry-point file's own entries always win last.

### `permissions` composes instead

Settings definitions resolve the same way — last stack wins the whole
top-level key — with one exception. A settings definition's `permissions`
is merged rather than replaced: `allow`, `deny` and `ask` union across
every definition that contributes them, deduplicated on the exact rule
string.

Without that, the key has one owner per render, and a stack that bundles
an agent has nowhere to put that agent's grants — contributing them takes
the whole allow list away from every stack it was layered with, silently.
Composition is what lets a stack ship the pre-approvals for the
definitions it ships.

So a settings definition of your own **adds** to the grants your stacks
contribute; it does not take the key back. To narrow, name the rule
again on the side you want:

- `deny` refuses it outright. Claude Code resolves `deny` ahead of
  `allow`, so it wins over any grant a stack contributed.
- `ask` turns a stack's pre-approval back into a prompt, which is what
  you want for something you mean to allow sometimes rather than never.

Both compose the same way `allow` does, so a stack you extend cannot
drop the rule you added.

Every other key — `model`, `env` — is still last-wins, and your
entry-point file still wins it.

## Workflow

```bash
agtk init [--stacks <url>]     # scaffold .agentic-toolkit/manifest.yaml
# … edit the entry manifest …
agtk sync                      # lock-if-stale + fetch + render in one shot
```

Or the three-step variant for CI:

```bash
agtk lock     # resolve refs to SHAs → .agentic-toolkit/lock.yaml (commit it)
agtk fetch    # hydrate the cache from the lockfile (CI; never resolves refs)
agtk render   # write platform-native files for each opted-in platform
```

Other commands:

- `agtk plan` — preview what will render without touching disk.
- `agtk status` — drift report between config / lockfile / cache /
  rendered state. Exits non-zero on any drift. Rendered state covers the
  files each platform's sidecar records, on both platforms; a Codex line
  opens with `codex:`. The managed keys of `.claude/settings.json` and
  `.codex/config.toml` are not compared.
- `agtk lock --frozen` — fail in CI if the lockfile would change.

Re-run `agtk lock` (or `agtk sync`) whenever you change the entry manifest,
want to bump pinned refs to current heads, or pin a new ref.
`agtk sync` re-locks when the entry manifest, or a local stack it composes, has
changed since it was locked. With `--dry-run` it previews that lockfile write
and leaves the file alone, though it still resolves refs and fills the cache.

### Refs and pins

A ref is a branch, a tag or a full commit SHA (40 or 64 hex digits; an abbreviated one is not a
ref). A name is matched whole, in the order `git fetch` looks it up, so a tag wins over a branch
of the same name. `agtk lock` records each commit SHA; a commit pin is its own ref, and `agtk bump
check` reports it `unmanaged`, since a commit has no newer version.

An entry without `@<ref>`, or with `@HEAD`, follows the remote's default branch, and the lockfile records that
branch's name. When one repository has several rows, the row that also answers the entries naming
no ref is marked `default: true`. A lockfile with several rows and no mark, where such an entry
exists, is refused: `the repository is pinned at several refs`; run `agtk lock`. An `agtk` older
than the mark refuses a lockfile that carries it, so every user of that lockfile needs to upgrade.
Where a tag has the default branch's name and another commit, a manifest that uses both `@main` and
no ref fails to lock; write `@refs/heads/main` or `@refs/tags/main` for one of them.

A locked commit is served even when its ref has moved past it, or has been renamed or deleted
upstream: it is fetched by SHA, or, from a server that does not serve a commit nobody
advertises, found in the history of the remaining refs. The verified commit is always the pinned
one. This does not repin: `agtk lock` fails for an entry that still names a gone ref, and `agtk
bump check` reports its pin as an error. A fetch that fails for any other reason, such as an
unreachable host, is reported at once.

## Rendering targets

`agtk render` writes Claude Code's layout and nothing else unless you say
otherwise. Add `platforms:` to your entry manifest to render additional
targets from the same definitions:

```yaml
stacks:
  - https://github.com/you/your-toolkit.git/.agentic-toolkit/catalog/stacks/default.yaml@main
platforms:
  - claude
  - codex
```

There are two `platforms:` fields and they answer different questions.
This one, on the stack, names the platforms a render *writes for*. The
one on an individual definition narrows the platforms *that definition*
is meant for, and a definition that omits it goes to all of them — so a
hook shelling out to a Claude-only binary, or a settings fragment in
Claude's `permissions` vocabulary, declares `platforms: [claude]` and is
skipped when the Codex adapter runs. Categories that carry context
rather than wiring — `instructions:`, `skills:`, `rules:`, `agents:`,
`commands:` — are usually meant for every platform and should leave the
field off.

Omitting `platforms:` is the same as `[claude]`. This lives in the entry
manifest rather than behind a `--platform` flag so that every render site —
your shell, a hook, CI, a colleague's checkout — reads the same answer
out of something committed. Naming a platform with no render adapter
fails the render rather than writing nothing.

Where each category lands, under the default `--scope project`:

| Category | `claude` | `codex` |
|---|---|---|
| `skills` | `.claude/skills/<name>/SKILL.md` | `.agents/skills/<name>/SKILL.md` |
| `commands` | `.claude/commands/<name>.md` | converted to a skill at `.agents/skills/<name>/SKILL.md` |
| `agents` | `.claude/agents/<name>/AGENT.md` | `.codex/agents/<name>.toml` |
| `rules` | `.claude/rules/<name>.md` | `.agents/rules/<name>.md`, indexed in `AGENTS.md` |
| `instructions` | `CLAUDE.md` managed region | `AGENTS.md` |
| `mcp` | `.mcp.json` | `.codex/config.toml` |
| `settings` | `.claude/settings.json` | `.codex/config.toml` |
| `hooks` | `.claude/settings.json` | `.codex/config.toml` |
| `workflows` | nothing | nothing |

A workflow definition (`<root>/workflows/<id>.yaml`, hatua's YAML format) renders nothing: no
adapter writes a file for it, and `agtk status` reports no drift for it. Read one through
`agtk workflow show <id> --json`, which resolves the entry manifest and its stacks the way
`render` does; `agtk workflow schema` prints the JSON Schema of that output. The entry manifest
has no `workflows:` list, so its workflows come from scanning `<root>/workflows/`; a stack file
may list them under `workflows:`. An older `agtk` rejects an unknown `workflows:` key in a stack
with `unknown_field`, so a shared stack that lists `workflows:` must be published only after the
binary release carrying the category.

Under `--scope user` the same layouts are written beneath your home
directory, with one exception: `mcp:` renders nothing for `claude`,
because Claude Code keeps user-scoped MCP servers in `~/.claude.json`
under a per-project map rather than in a `.mcp.json` of its own.
For `codex`, the instruction file is `~/.codex/AGENTS.md`, where Codex
reads a user's instructions, and its rule links are absolute paths. A
`~/.codex/AGENTS.md` you wrote yourself makes the render refuse until you
pass `--force`; move what you want to keep into an `instruction` first.
`$CODEX_HOME` is not read: the render writes under `~/.codex`.

Where a definition is *almost* portable, an extension block carries the
difference rather than a second definition. An MCP server told which
client it is serving takes a different argv under each, so it declares
`extensions.codex.args` and stays one definition — splitting it would
rename it, since the definition's name is the name the server is
addressed by.

An agent's `model:` names one of Claude's models, so it is not written for
Codex. The subagent inherits the session's model, and the render says so
for each agent that names one; `extensions.codex.model` pins a Codex model
instead. An agent's `extensions.codex.mcp_servers` names `mcp`
definitions, and each is written into the agent's file as `.codex/config.toml`
holds it: a name with no server rendered for Codex, because nothing has it, it
is narrowed to another platform or Codex cannot take it, is left out and
reported. `extensions.codex.skills_config` is a
list, written as `[[skills.config]]`.

Some of what Claude renders has no Codex form. An agent's `tools:` does
not restrict the Codex subagent, and the files beside its `AGENT.md` are
not written; the render reports each on its own line, the first only while
`extensions.codex.sandbox_mode` is unset.

A converted command, and a skill with
`extensions.claude.disable_model_invocation`, gets an `agents/openai.yaml`
that keeps Codex from offering it to the model, and opens with a line
telling the model to run it only when asked. A skill that ships its own
`agents/openai.yaml` keeps that one, and the render says so.

Codex expands no `${VAR}` in an MCP server. The adapter translates these
forms, and no other:

| In the definition | In `.codex/config.toml` |
|---|---|
| `env` entry `NAME: ${NAME}` | `env_vars = ['NAME']` |
| header `X: ${VAR}` | `env_http_headers = { X = 'VAR' }` |
| header `Authorization: Bearer ${VAR}` | `bearer_token_env_var = 'VAR'` |

A server with a reference anywhere else in `command`, `args`, `env`, `url`
or `headers`, `${VAR:-default}` included, is left out, and the render names
it and the field. `extensions.codex` gives such a server a form Codex takes:
`args` and `url` replace the canonical ones, a name in `env_vars` replaces
the `env` entry of that name, and `bearer_token_env_var` replaces an
`Authorization` header. The catalog's two do it this way:

- **Context7** reads `CONTEXT7_KEY` on Claude and `CONTEXT7_API_KEY` on
  Codex. Export both to use one key on both.
- **Penpot** reads `PENPOT_MCP_URL` on Claude. On Codex it is the local
  server, `http://localhost:4401/mcp`. A remote Penpot's URL carries your
  MCP key, so add it to `~/.codex/config.toml` under another server name,
  where it is not committed. Don't do this if you render with `--scope
  user`: agtk then owns `mcp_servers` in that file, and the next render
  drops a server you added by hand.

Codex takes `extensions.codex.bearer_token_env_var` on a streamable http
server only; on a stdio server the render leaves it out and says so.

Three things to know before opting into `codex`:

- **`AGENTS.md` becomes agtk's file.** It is rewritten from your
  `instructions:` on every render, plus an index of your `rules:` —
  Codex has no rules-discovery mechanism, so without the index a rule is
  written where nothing reads it. If you already have a hand-authored
  `AGENTS.md`, the first render refuses until you pass `--force`, so move
  anything you want to keep into an `instruction` definition first.
  There is no longer any path by which an `AGENTS.md` you wrote reaches
  `CLAUDE.md`: agtk owns the one and generates the other.
  `CLAUDE.md` is unaffected: the two files are built independently from
  the same `instructions:`, and neither reads the other.
- **A command and a skill sharing a name collide on Codex**, since both
  land at `.agents/skills/<name>/SKILL.md`. The skill wins and the
  command is skipped, with a line on stdout saying so. Nothing changes on
  Claude, where the two have separate destinations.
- **A `prompt` hook handler and an `sse` MCP transport are skipped**, and
  reported on stdout — by a dry run as well as a real render, so
  `--dry-run` shows you what a render would leave out. Codex parses a
  prompt handler but never runs it, and has no sse client. The same
  definitions still render for Claude in the same pass. A hook's
  `fail_closed` is dropped without a line of its own: a Codex hook
  blocks by the exit code it returns, so there is no key for it to go
  to.

`.agents/` is agtk's output for this platform, so nothing you maintain by
hand belongs inside it: a repo ignores a rendered root wholesale, and that
ignore rule reaches whatever is committed underneath. The memory store's
default sits in the Toolkit namespace, not in a rendered root, for exactly this reason — see **Toolkit namespace**
in [CONTEXT.md](../CONTEXT.md).

### What a render refuses to replace

In `CLAUDE.md`, agtk owns what is between the `<!-- BEGIN AGTK MANAGED -->` and
`<!-- END AGTK MANAGED -->` lines and keeps the rest. A marker counts only alone on its line, so
naming one in a sentence or a code span is safe. A file with marker lines other than one BEGIN
followed by one END is refused and left as it is, as is an instruction body with a marker line.

A file that no `.agtk-manifest.json` records makes a render refuse until you pass `--force`. A
directory where a render writes a file is replaced when it holds only recorded files or none;
`--force` does not remove your files, so move them out first. The same goes for a file of yours
where a render needs a directory.

### Before your first render

Move the MCP servers, hooks and permissions you already have into definitions, or the render
replaces them. In `.claude/settings.json`, `.mcp.json` and `.codex/config.toml`, agtk owns each
key it renders, as a whole: entries you wrote under that key, before the first render or since,
are gone after the next one. A key an earlier render wrote stays agtk's until a render with
nothing to put there removes it, entries you added since included. Keys no render has claimed are
preserved. There is no refusal and no `--force` check for this, and `--dry-run` names the files
without listing what a render drops.

- **Claude Code.** The keys are `mcpServers` in `.mcp.json`, and `hooks`, `permissions` and every
  other key a settings definition names in `settings.json`.
- **Codex.** The keys are dotted paths: `mcp_servers`, `hooks`, `features.hooks` and every key a
  settings definition names. A key that names a table claims the whole table.

This applies to `--scope user` too, where the files in your home directory are usually not under
version control, so nothing restores them. Claude Code's user scope writes no MCP servers; Codex's
does.

### Local files have to be tracked by git

In a git repository, `agtk` reads a local definition, context file, local stack or bundle companion
only when git tracks it, so `git add` a new one before rendering it (staging is enough). Without
this, a branch could name a file you never commit, such as `.env`, as its context file or link to it,
and a render would copy it into `CLAUDE.md`. The command fails naming the file, and for a link the
file it leads to:

```text
git does not track notes.md; `git add` it only if it is meant to be committed
.agentic-toolkit/repo.md leads to .env, which git does not track; point it at a committed file
```

If you did not write the file it names, look at what the branch changed before you stage anything: a
staged file is read, and the next commit publishes it.

The rule covers every command that resolves (`lock`, `sync`, `render`, `plan`, `status`,
`bump check`, `workflow show`); a bundle's
companion is read, and so checked, by the commands that compare or write rendered files. It does not
cover the entry manifest, the lockfile or the memory store. Files a scan does not read, such as
editor swap files beside your rules, are ignored as before, but every file inside a skill or agent
bundle is part of it. Refused as well:

- a file marked `skip-worktree` or `assume-unchanged`, which may hold values you never committed;
- the files of a submodule. Name the submodule's repository as a remote stack, or render from it with
  `--source`;
- a name git holds in another spelling: another letter case, or on macOS an accented name written
  decomposed. Rename the file to the name `git ls-files` prints.

An edit to a tracked file is read before you commit it. A `--source` or `--with` tree is judged by its own repository. A project in no
git repository has no such rule; where there is a repository that git cannot list, the command fails
with git's message.

### Symbolic links in a project

A rendered file is replaced by rename, never written through: a link at its name becomes a regular
file (an untracked one needs `--force`). Every path a project render reads, writes or removes
(rendered files, `settings.json`, `.mcp.json`, `CLAUDE.md`, `.codex/config.toml`, the
`.agtk-manifest.json` sidecars and every file they record) has to stay inside the project and out of
any `.git` directory once its links are followed, since a repository can commit a link. Otherwise
that platform's render writes nothing and `agtk status` reports the refusal.

Links that stay inside the project work: `CLAUDE.md -> AGENTS.md`,
`.claude/skills -> ../.agents/skills`, `.claude` as a link to another folder of the project. For an
existing link that leads outside, such as `.claude/skills` into a dotfiles repository, remove the
link and render again. A bundle that carries a `.git` directory is refused; remove the folder from
the definition. A sidecar entry that climbs out of its root with `..` fails until it is deleted.

What `agtk` reads from the project to resolve it (the context file, local definitions and local
stacks, `--with` ones included) may be a relative link to a regular file inside the project and
outside any `.git` directory. An absolute link, one that leaves the project (for a `--with` stack,
the directory holding its `.agentic-toolkit/`, or else its own) and a directory that `agtk` scans and
that is a link, or lies under one, fail the command, even when the directory stays inside the
project.

A link that agtk would otherwise pass over fails the command too: one whose target does not exist,
and a skill, agent or command group that is a link to a directory.

The entry manifest, the lockfile and the review manifest may be a
link, or sit under one, as long as it leads to a place inside the project (for a lockfile under
`--source`, the apply directory) and outside any `.git` directory. Otherwise every command that uses
the file fails before it reads or writes it. A path you give with `--config` or `--with` has to stay
inside the working directory or, when it is elsewhere, inside the git repository it is written in.
Outside any repository it is yours to choose, links included.

`--scope user` is exempt from the check on rendered paths: only you can place a link in your home
directory, so a directory you link elsewhere is followed. A link at a rendered file's own name is
still replaced by a regular file, so link the directory rather than the file.

## A custom review manifest

A repo that declares no review manifest gets the built-in one, and `agtk
code-review init` writes that same manifest into the repo for you to edit. One
that writes `.agentic-toolkit/code-review/manifest.yaml` replaces it whole; the
field reference is in [`CONFIG-SCHEMA.md`](CONFIG-SCHEMA.md).

The built-in review is one reviewer: a `unified` run covering correctness,
security and performance, with no judge, no validator and no attacker. Its
findings go to whoever fixes the change, which weighs each one against the code
(see ADR 0043). It declares four panels:

| Panel | Reviewers | Used for |
|---|---|---|
| `default` | `unified` on Claude Opus | a local review (`worktree`) |
| `default-codex` | `unified` on codex `gpt-6.2-sol` | a pull request (`pr`) |
| `secured` | `unified` and `security` on Claude Opus | a local review of a change carrying a risk signal |
| `secured-codex` | `unified` and `security` on codex `gpt-6.2-sol` | a pull request carrying a risk signal |

Each codex reviewer runs at the tier of its Claude twin: Fable pairs with
`gpt-6.2-astra`, Opus with `gpt-6.2-sol`, Sonnet with the terra family and Haiku
with the luna family (ADR 0043). Name a codex model by its full id — the codex
CLI refuses a bare family name such as `sol` on a ChatGPT account.

Each panel falls back to its twin on the other provider when its own provider
blocks or is missing. A change carrying one of the signals `auth`, `crypto`,
`concurrency`, `sensitive-data` or `ci-cd` raises to the `secured` panel of the
context; size alone raises nothing. The other signals (`fix-revert`,
`migrations`, `iac`, `bugfix-lines`) and the `referencing_files` count are
available to a custom manifest's rules.

A custom manifest may still name a judge, a validator, an attacker and a
quorum. Four things in a panel decide how its findings are weighed and whether
they are checked.

- **`judge`** is optional, on the manifest and on each panel. A panel that
  resolves none reports its reviewers' findings as the review: findings from
  different runs on the same path whose line ranges overlap (share at least one
  line), under the same category (case and surrounding whitespace aside), are
  folded into the most severe of them;
  ranges that only touch are not. Two findings
  from one run are never folded together.
- **`validate`** decides whether every candidate finding is put to a
  `validator`. `true` validates in every context. `false` validates in none,
  pull requests included. Left unset, it validates only in a context that
  posts, because a false finding on a pull request is published and blocks
  approval, so a panel that leaves it unset needs a validator, its own or the
  manifest's. When nothing checked the findings, a local run says so: `These
  findings were not checked: this panel does not validate, or no validator run
  answered.` The same is reported as `"validated": false` in `--json`, beside
  `"validates"`, which says whether the panel asked. A posted review carries
  its "These findings were not checked" banner only when the panel asked for
  validation and no validator answered; a panel set to `validate: false` asked
  for its findings unchecked. A finding the validator was asked about and did
  not answer is marked `not_validated`.
- **The attacker is a reviewer like any other.** `builtin:attacker` is a prompt
  that starts from "how do I make this fail in production?" and files each
  finding under the axis the failure belongs to. Declare it under `reviewers:`
  and list it in a panel to run it.
- **`solo:` names reviewers that run one instance whatever the `quorum`.** The
  attacker belongs there: its corroboration comes from the axis reviewers
  beside it, so a second copy adds cost and no vote of a different kind. Every
  name in `solo` must also be in the panel's `reviewers`, or the manifest is
  refused. A panel's cost is one run per solo reviewer plus `quorum` runs for
  every other.

A manifest that declares a judge and a validator runs both, as here:

```yaml
reviewers:
  correctness: {provider: claudecode, model: sonnet, prompt: builtin:correctness}
  attacker:    {provider: claudecode, model: opus,   prompt: builtin:attacker}
judge:     {provider: claudecode, model: opus,   prompt: builtin:judge}
validator: {provider: claudecode, model: sonnet, prompt: builtin:validator}

panels:
  standard:
    reviewers: [correctness, attacker]
    solo: [attacker]
    validate: true
    quorum: 2
```

Every finding must state a failure scenario, whichever prompt a reviewer runs.
A finding without one is refused and counted, and a reviewer whose findings were
all refused is reported as not having answered. A finding the validator can
neither confirm nor disprove is kept one severity lower and marked unverified.

## Review notes

A repo's own review rules are **Review notes** (see [CONTEXT.md](../CONTEXT.md)):
Markdown files directly in `.agentic-toolkit/code-review/notes/`. They are
independent of the review manifest, so a repo on the built-in panels writes
notes and nothing else. Each note that applies is injected raw into every
reviewer's prompt under `# Review notes`, in filename order; a subdirectory of
`notes/` is not read. A rule a reviewer finds broken is filed under the
category `conventions:<short-rule-slug>`.

A note may open with front matter, which may set two keys and no other:

```markdown
---
paths: ["source/**/*.go"]   # globs; the note applies only when the change touches one
include: [CONTEXT.md, docs/ARCHITECTURE.md]   # repo files injected beneath the note
---
What a Go change in this repo is held to, and the documents that state it.
```

- **No front matter** means the note applies to every review.
- **`paths:`** globs (`**` spans path segments, `*` and `?` stay within one) are
  matched against everything the change touches since its origin base, after
  the review's exclusions. A later pass that reviews only the latest commits of
  a branch is held to the notes the whole branch is, and an excluded file
  brings in no note.
- **`include:`** names files by their path from the repo root. An absolute
  path, one that climbs out through `..`, or one naming a directory is refused.
  An include the commit the notes are read at does not hold is reported — in the dry run, the
  `--json` output's `missing_includes` and the posted review — and the review
  goes on without it.
- Any other key, or front matter that is never closed, is refused.

Notes and everything they include are **read at the origin base**, or at the
[rules base](#stacked-changes) of a stacked change, never from
the branch under review or the working tree: a branch must not write the rules
its own change is judged against (ADR 0045). A note the branch adds is
therefore not read until it has merged. `--dry-run` names the notes that apply,
and `--json` lists them under `notes`, the notes a stack carries included.

`agtk code-review notes` prints every note at a commit (`--ref`, `HEAD` by
default) with the paths it applies to and what it includes, the notes a stack
carries first. It is for a reader with no change to match the paths against,
such as the `repo-code-review` skill of the `repo-review` stack, whose reviewers
hold the whole repository to them.

### Stacked changes

The branch below a stacked change is unmerged, so its rules come from the
branch the stack lands on, read at the **Rules base** (see
[CONTEXT.md](../CONTEXT.md)). The manifest, prompts, notes and their includes,
the entry manifest, stacks and lockfile are all read there. The diff, a note's
`paths:` and a finding's origin are still measured against the branch below.

- A pull request above the lowest of a GitHub stack gets this by itself, and
  its documents are read at the tip of the landing branch. A landing branch that
  cannot be read fails the review.
- A local review of a stacked branch takes `--base <branch below>` and
  `--rules-base <landing branch>`. `code-review run`, `explain`, `panels` and
  `loop run --local` accept `--rules-base`; the manifest then comes from the
  rules base rather than the checkout.
- A pull request in no stack, or the lowest of one, has no rules base.

### Notes a stack carries

A stack may list **review notes** in a `review-notes:` list, as definitions of
the `review-note` category (`.agentic-toolkit/catalog/review-notes/<name>.md`).
A note has a repo note's front matter, `paths:` and `include:`, and no other
key. Its `include:` is `instructions/<name>` or `rules/<name>`, naming a
definition the same stack lists, so the rule a stack renders into `CLAUDE.md`
and the rule a review holds a change to are one file. The default stack ships
its git and comment rules this way, as the notes `git` and `comments`, and one
note for each of [the repo's own documents](#the-repos-own-documents). No adapter writes a file for a review note.

A review resolves the stacks the entry manifest names **at the origin base**, or
at the [rules base](#stacked-changes) of a stacked change, never the branch's
own. In this list, the base is that commit:

- Local stack files, the manifest and the lockfile are read from git at the
  base, so a branch that edits the committed lockfile does not change which
  commit of a remote stack its review reads.
- Remote stacks are read at the base lockfile's pins from the machine's source
  cache only. A base that commits no lockfile is read at the machine's
  lockfile's pins instead. A review never fetches and never resolves a ref
  live. A pin the lockfile lacks, or content the cache lacks, fails the whole
  review. A committed lockfile that does not parse, has an unsupported version
  or lacks a pin blocks every review against that base, the review of its own
  repair included, so the repair lands at the base outside the review: `agtk
  sync` on the branch writes a lockfile the review never reads. A change that
  bumps a pin is reviewed once the base's pin is cached, and syncing the branch
  caches the branch's pins instead. The review skills, `panel-code-review` and
  `review-pull-request`, cache the base's pins before they review, running
  `agtk fetch` in a temporary worktree of the base, so only the lockfile
  the base commits is read. A person running `agtk code-review` directly caches
  them with `agtk fetch` on a checkout of the base. With no lockfile at the base, `agtk sync` supplies what the machine's lacks.
  A repo whose stacks are all local needs no lockfile.
- Stack notes are read before the repo's own, in name order. A repo note with
  the same file stem replaces a stack note, and of two stacks that both carry
  one, the later-listed wins. There is no exclusion list: a repo that disagrees
  with a rule writes a note of that name.
- A review note among the repo's own definitions (under the definitions root)
  is refused at `render` and is an error in a review, because that tree is the
  branch's to write. Put the note in `.agentic-toolkit/code-review/notes/`.

`--dry-run` and the posted review name each stack note's stack and the sha it
is pinned at. In `--json` they are listed under `stack_notes`, each with
`name`, `path`, `stack_url`, `stack_path` and `stack_sha`. See ADR 0050.

### The repo's own documents

The default stack knows three documents a repo may carry to state its own rules:

| Document | States | Written by |
|---|---|---|
| `docs/THREAT_MODEL.md` | who is trusted, which input is not, what may be logged, which risks are accepted | `write-threat-model` |
| `docs/ARCHITECTURE.md` | the modules and the invariants a change must keep | `write-architecture` |
| `DESIGN.md` | the visual design system, in the DESIGN.md format | `write-design` |

Adding the file is all a repo does. The `repository-documents` instruction tells
a session when to read each, and the review notes `threat-model`, `architecture`
and `design` tell reviewers to. A document the repo lacks changes nothing.

Every review writes the base's Markdown files to a directory beside the copy
under review, on a pull request as they stand at the tip of the branch it lands
on (for a stacked one, the branch the stack lands on), and in a local review at
the origin base, or the [rules base](#stacked-changes) when there is one. It names it in the prompt under "Base documents", so a note
can point at a document by its path instead of including its text. Instruction
files such as `CLAUDE.md` are left out, as they are from the copy. A document
therefore governs reviews once it has merged, and a branch cannot excuse itself
by editing it. A repo note can point at any other Markdown file the same way.

`SECURITY.md` is for people reporting a vulnerability, not for agents:
`write-threat-model` creates it too when the repo has none. See ADR 0066.

Nothing else is read by default. A repo with no notes, and no stack carrying any,
gets no repo section in its prompts; the reviewer still reads the whole tree. A review manifest that sets
`conventions:` is refused: move each document it lists into a note's
`include:`.

## Questions from the review loop

When the review loop on a pull request cannot decide something, it asks the
owner there: an **Owner question** in [CONTEXT.md](../CONTEXT.md).

- `agtk code-review ask --pr N` posts one comment thread per question, as the
  review App or through the relay, and labels the pull request
  `agtk:needs-human` with your token. The label has to exist: create it with
  `agtk backlog labels sync --repo owner/repo`.
- Reply on the thread, from an account that can push, with a line the question
  offers: `agtk: defer`, `agtk: direct <how>`, `agtk: more`, `agtk: cleared` or
  `agtk: stop`.
- `agtk code-review answers --pr N --apply`, run from a checkout of the pull
  request's head branch, applies the answers to the loop's ledger and removes the
  label once no question waits. Without `--apply` it only reports. When the loop
  has no ledger, it refuses.
- `agtk pr wait` exits 9 when nothing else needs action and a question waits. A
  question waits until its answer is applied, whatever was replied. It reads the
  questions through GitHub's API, so it needs no checkout of the repository.
- The label is only a signal. Taking it off by hand changes nothing.

A loop that used all its passes asks nothing there. Ask the agent to raise the
cap, or run `agtk code-review loop raise --phase <local|pr> --max <n>` yourself;
ten passes are the most a phase takes (ADR 0076).

The loop keeps its ledger on the branch `agtk-state` of `origin`, one file per
pull request branch, so any clone can go on with it (ADR 0067). agtk creates that
branch and pushes to it with your own git credential, and every step of the loop
needs GitHub to answer. Do not protect the branch or delete it, and allow it
where your rules restrict new branches. Everybody who can read the repository can read it, dismissal
reasons included; `agtk code-review approve` never does.

A finding answered `agtk: defer` or `agtk: cleared` stops blocking
`agtk code-review approve` once its own thread and the question's are both
resolved. The head still needs a complete review, submitted after the base branch
was last changed or force-pushed; after such a change, run
`agtk code-review run --pr <N> --force`. A finding you were asked about
and did not answer keeps blocking, even with its thread resolved.

What each reply does, and why a pull request opens even when the review before
it did not end clean, is in
[FEATURE-FLOW.md](FEATURE-FLOW.md#when-the-loop-asks-you) (ADR 0068).

## Rating a pull request's risk

`agtk pr assess owner/repo#N` rates an open pull request `low`, `medium` or
`high`, from facts about it and from a model's reading of the change, and prints
one JSON object. The level is the higher of the two. Nothing is written to GitHub
(ADR 0080).

```json
{
  "version": 1,
  "repo": "owner/repo",
  "number": 7,
  "head": "<the rated commit>",
  "base": "main",
  "level": "high",
  "reasons": [{"rule": "dangerous_path", "level": "high", "detail": ".lydite/components.yml"}],
  "referral_pending": false,
  "model_level": "medium",
  "model_reasons": [".lydite/components.yml: a wrong entry leaves a component unchecked"]
}
```

`reasons` holds what the facts forced. The facts rate the pull request `high` when
any of these holds, and `low` otherwise:

| `rule` | Holds when |
|---|---|
| `merge_block` | the branch has no manifest, or no `merge:` block |
| `approval` | the latest deciding review of the review App is not an approval of the head, or was not submitted after the base branch was last changed, by hand or by GitHub, or force-pushed |
| `checks` | a check run, status or workflow run of the head is not green, or the head has none (`lydite/referral` and skipped checks alone are none). A check of an older run of a workflow is left out only when a newer run of it for the pull request has a check of the same name that is not skipped. Also when a check that is not left out or skipped belongs to a `pull_request` workflow run created before the base branch was last changed or force-pushed |
| `threads` | a review thread is unresolved |
| `dangerous_path` | a dangerous path changed, or a setting that names one cannot match |
| `diff_size` | the diff is over 256 KiB, too large to give the model whole. No run is made, and nothing is cut |
| `hidden_contents` | the model is not given a changed file's contents: its diff is not valid UTF-8 or holds a NUL byte, it is an added, moved or removed submodule, or its diff adds or removes a line starting `oid sha256:`, as a Git LFS pointer does. One reason per file, a real binary file or text in another encoding included |

A model also rates the change, and may raise the level the facts give, never
lower it: `model_level` and `model_reasons` are its answer. It is Claude Sonnet
through the `claude` CLI, which must be installed and signed in, unless
`merge.assessment` says otherwise. It reads the title, the description, the whole
diff and a copy of the code at the head, with no credential and no write access.
A binary file, one whose diff is not valid UTF-8 or holds a NUL byte, is named in the
diff without its contents, and rates the pull request `high` under `hidden_contents`.
The author of a change can put such bytes in any text file, so a real image, and text in
another encoding such as Latin-1, rates `high` too. Non-ASCII text in UTF-8 is given in full. Those bytes do not count towards the 256 KiB of `diff_size`.
An added, moved or removed submodule is in the diff as its commit ids, without the
code they hold, and rates `high` under `hidden_contents` as well. So does an
added, changed or removed Git LFS pointer, which is in the diff without the file it
stands for. A text file with a changed line starting `oid sha256:` is taken for one.
It runs even when the facts already rate `high`, for its reasons.

A run that fails, is blocked or gives no usable answer leaves no rating. Where the
facts already rate `high`, the rating is printed without `model_level`, with the
failure in `model_error`.

A re-run keeps the creation time of its workflow run, so re-running checks after the
base branch changed does not lower the level. Close and reopen the pull request, or
push a commit. Commit statuses and the check runs of other Apps are not dated, so a
green one from before the change still counts as green.

A thread wholly by the bot of lydite's App (`--lydite-app`) is left out; one that
anybody else wrote in counts. A pending `lydite/referral` sets `referral_pending` and
leaves the level alone, unless the head has no check or status beside it.

The command exits 0 with a rating whatever the level, 1 when it cannot determine
one (it then prints none), a failed model run included, and 2 for a flag or argument-count error. A pull
request that is not open, or that moves or is retargeted while it is read, gets no
rating.

Run it in a checkout whose `origin` is `owner/repo`: it reads the changed files
with git, fetching the commits it lacks. Both names of a renamed file and every
deleted file count.

For a stacked pull request the changed files and the diff are those between where
the head left the stack's base branch and the head, so they include the work of the
unmerged pull requests below it. Approval, checks and threads are only the named
pull request's, so rate each lower one on its own.

It reads GitHub with `GH_TOKEN`, then `GITHUB_TOKEN`, then
`gh auth token`; the token needs read access to contents, pull requests, checks,
commit statuses and actions (`actions: read`). Inside a CI job of the same pull
request, that job's own check is still running, so the rating is `high`.

### The `merge:` block

```yaml
merge:
  ceiling: low               # required: low or medium
  review_app: my-review-app  # required: slug of the GitHub App that approves
  dangerous_paths:
    - deploy/**
    - .agentic-toolkit/code-review
    - .agentic-toolkit/lock.yaml
```

The block is read from `.agentic-toolkit/manifest.yaml` at the tip of the branch
the change lands on, which for a stacked pull request is the stack's base branch.
A pull request cannot change the rules that rate it, and no flag chooses another
manifest. An invalid block is an error.

An `agtk` that does not know `merge:` rejects the whole manifest, so add the block
only once every `agtk` that reads it is a release that carries it. The same holds
for each key added inside the block.

`ceiling` is the highest level at which a pull request may be merged. `assessment`
configures the model run: `provider` (`claudecode`, the default), `model`
(`sonnet` by default) and `prompt`, a file under `.agentic-toolkit/` that replaces the built-in prompt. The
prompt is read at the same commit as the block, and one that is missing or empty
fails the run.

`codex` is refused as `provider`, and counts as a failed run. Codex takes no
per-tool grant, so its run could read any file you can, and text in the pull
request could have it print a secret in `model_reasons`.

These paths are dangerous in every repository: `.github/workflows/**`,
`.github/actions/**`, `.lydite/**`, `.agentic-toolkit/manifest.yaml` and the
`assessment.prompt` file. `.agentic-toolkit/code-review` and
`.agentic-toolkit/lock.yaml` are not built in. The first decides how later pull
requests are reviewed, and the second pins the stacks whose hooks and MCP servers
are rendered, so list both in a repository that merges on the rating.

`dangerous_paths` adds globs: `*` stays within one path
segment and `**` crosses them. A pattern whose last segment has no `*` or `?`
covers that path and everything below it, so `deploy` covers the directory's
files. `**` must be a whole path segment (`dir/**/*.sh`). A pattern that uses
`**` any other way, or has brackets, braces, a backslash or a leading `!`, rates
every pull request `high`.

## Memory store

`agtk memory` manages a repo-resident store of durable notes about your
codebase — invariants, rationale, gotchas and dead ends that cost real
exploration to learn. It defaults to `.agentic-toolkit/memory/`,
is committed, and is reviewed in PRs like any other source. Set
`memory.root` to put it somewhere else; keep that somewhere outside every
platform's rendered tree, for the reason **Toolkit namespace** gives in
[CONTEXT.md](../CONTEXT.md).

agtk reads the store from `.agentic-toolkit/memory/` unless `memory.root` says
otherwise. It does not read `.memory/` or `.agents/memory/`: a store left there
reads as an empty one, so move it by hand. See [MIGRATION.md](MIGRATION.md).

Wherever you put it, the pre-approved permissions for reading the index and
staging candidates follow it: the `claude` adapter builds them from the root
you configured and appends them to `permissions.allow`, so moving the store
does not leave the explorer prompting on every delegation. They are appended
only where your stack already pre-approves something — a deny-only
`permissions` block is left as it is.

```bash
agtk memory index               # regenerate INDEX.md (scaffolds the store)
agtk memory anchor              # stamp blob hashes into note anchors
agtk memory audit               # report notes whose anchored files changed
agtk memory lint                # structural check for CI, notes and candidates
agtk memory search [--files a,b] [words…]
                                # rank notes against files and words, count no read
agtk memory show <name>         # read one note, and count the read
agtk memory stats               # size, staleness, hit rate
agtk memory hits fold [--check] # move the local read log into a committed shard
agtk memory candidates          # list the findings staged for curation
agtk memory curate              # rule on the staged candidates (calls a model)
```

Every command takes `--json`. Nothing here calls a model except `curate`:
every other subcommand is deterministic, so they are safe in hooks and CI.

`search` is how the explorer finds the notes that bear on a question. It ranks
them by the files and words you name, with a note anchoring a named file above
any that matches on words alone, and it scans the notes on every call, so a
result always reflects what is on disk. It records no read and marks a stale
note without demoting it; open a result with `show`, which is the read that
counts. See `docs/adr/0023-memory-retrieval-is-a-file-scan-behind-a-ranker.md`.

`stats` also reports where the store is, which is how an agent finds it
without re-deriving resolution from the manifest:

```json
{ "root": ".agentic-toolkit/memory", "project_root": "." }
```

`root` is where notes and candidates live — `memory.root` if the entry
manifest sets one. `project_root` is the repo that anchor paths are
relative to. They are normally different directories, though
`memory.root: .` collapses them; either way, resolve an anchor against
`project_root` and never against `root`. What `--source` changes is where
each is derived from — the store belongs to the consumer, not to the
source tree.

Both are relative to the working directory when they sit below it, and
absolute otherwise. Do not read `memory.root` out of the manifest instead:
`--source` changes where `root` is derived from, so a value read out of
the manifest by hand can name a different directory than the one `agtk`
uses.

A note is a markdown file with frontmatter:

```markdown
---
name: lockfile-pins-shas-not-tags
kind: invariant
description: Lock resolution pins commit SHAs, never tags.
anchors:
  - path: internal/resolver/graph.go
  - path: internal/lockfile/*.go
confidence: verified
---

`agtk lock` resolves `extends:` graphs to commit SHAs, never tags — see
`internal/resolver/graph.go:88`.
```

Write the `path:` entries; `agtk memory anchor` fills in the hashes and
expands the globs. Anchor paths are relative to the repo root (the directory
holding `.agentic-toolkit/`), stay inside it, and are one directory level deep — `**` is
rejected rather than silently truncated.

`audit` never writes: staleness is recomputed from your working tree on
every run, so `confidence:` stays your own judgment about whether the claim
was checked. `lint` is the CI command, and it deliberately passes on a
stale store — a rename in an unrelated PR should not go red. It also reports
each staged candidate whose frontmatter does not parse, with the file and
the YAML error, and fails on it: such a candidate is otherwise dropped from
the backlog in silence. An unquoted colon inside `about:` is the usual cause.

### Curating candidates

`agtk memory curate` runs the curator over the candidates staged in
`candidates/`, or over stale notes with `--stale`, through the provider that
`memory.agent` names in the entry manifest. It is the one memory command that
calls a model, and it has no default provider. Naming notes scopes the run to
them and the candidates that target them, `--limit N` points it at the oldest
`N` candidates, and `--dry-run` reports what it would do and writes nothing.

When the run ends, `agtk` checks the curator's completion report against the
store, in both directions: what the report claims happened did, and everything
that happened is in the report. Only if that check passes does `agtk` itself
delete every candidate the report names as resolved that is still in
`candidates/`, and print each one as a `cleared:` line (a `cleared` list under
`--json`). No model is involved in that step, and nothing is cleared when the
check fails or under `--dry-run`. A candidate the curator already deleted is
simply not listed.

`curate` exits non-zero when:

- the completion report does not match the store. Nothing is rolled back and
  nothing is cleared, so the store is as the run left it.
- the run is the backlog job — no notes named, no `--limit`, no `--stale`, no
  `--dry-run` — and a readable candidate is still in `candidates/` without
  having been reported resolved. A scoped, limited, stale or dry run is not
  expected to rule on every candidate, so a candidate that remains there is
  not an error.
- a candidate in `candidates/` cannot be parsed. Each is listed at the end of
  the run as an `unreadable:` line (an `unreadable` list under `--json`), and
  is never cleared. The curator cannot repair one, so it is yours to fix;
  `agtk memory lint` names the file and the error.

To put the store somewhere else, set it in your entry manifest:

```yaml
memory:
  root: docs/memory
```

`memory:` is an entry-manifest field only — a stack file has no such key,
so one that sets `memory:` fails to parse. Where your repo commits its
notes is not a shared stack's business.

### Bump cooldown

`bump.cooldown_days` is the minimum age, in days, a tag must have before a
bump to it is accepted. It defaults to `7`; `0` disables the cooldown and a
negative value is refused.

```yaml
bump:
  cooldown_days: 14
```

The age is the later of the commit's date and the annotated tag's date. Whoever
made the commit or the tag sets those dates, not the push, so any tag, annotated
ones included, can pass the cooldown.

`bump.catalog` is a directory of the repo, relative to its root, that holds the
catalog the bump scan reads. An absolute path, or one that climbs out of the
repo with `..`, is refused. The scan reads the stack files under
`.agentic-toolkit/catalog/stacks/`; when that directory does not exist and a root
`stacks/` holds a stack-shaped `.yaml` or `.yml` file, it reads `stacks/` instead,
so a repo that keeps its catalog at the root with `bump.catalog` has its stacks
scanned. A file there is stack-shaped when it is a map with a top-level `extends`,
or whose every top-level key is a Stack key and one is a category; `root` and
`description` alone do not count. A map with a `root` and a key that misses a
category by case or one trailing `s`, such as `skill:`, is read as a stack too,
so the check fails naming the file and the key instead of skipping it. Every
other file there, including one that is not valid YAML such as a Helm template,
and a stack-shaped one when `.agentic-toolkit/catalog/stacks/` exists (reason
`shadowed by .agentic-toolkit/catalog/stacks`), is left out of the scan and named in the report as
`stacks/<file>: skipped (<reason>)`; under `--json` the same files
are listed in the body's `skipped` array, each as `{path, reason}`.
Every scanned stack file must resolve its bare names under the same root as
`bump.catalog`; a stack whose root differs fails `bump check` with a
`RootMismatchError`.

`bump:` is an entry-manifest field only, and it is accepted from v0.27.0. A
manifest carrying it is refused by every binary released before that, because
parsing is strict and an older binary does not know the key. The same holds for
`bump.catalog`: a manifest that sets it is refused by every binary released
before that key existed.

### Hit counts

`show` appends each read to `<root>/.hits.jsonl`, which is gitignored and so
belongs to one checkout. `agtk memory hits fold` writes those reads to one
committed shard, `<root>/hits/<date>-<branch>-<suffix>.json`, holding each
note's read count and its first and last read, and only then empties the
local log; a fold that cannot write the shard leaves the log as it was. It
never commits: the shard is left in the working tree for your own commit.
Every fold names a file no other fold names, so branches that both fold do
not conflict. With `--check` it writes nothing and exits non-zero while the
local log holds reads that are not folded, and an empty or missing log writes
nothing.

`curate` compacts the shards into `<root>/hits.json` once its completion
report has passed the check above, on every real run — backlog, `--stale`,
scoped or limited — and never under `--dry-run` or when the check fails. The
file is written through a temporary file and a rename, then the folded shards
are removed, and no model is involved. A shard that cannot be read is left in
place and reported as a `hits:` line; a `hits.json` that cannot be read fails
the run and leaves the shards alone. A merge conflict in `hits.json` is
resolved by taking either side, and the reads only the other side held are
lost.

`stats` reads the compacted file, the shards and the local log together. The
hit rate is still the distinct notes read over the notes, and a read counts
only for a note that still exists. `cold` lists every note with no read
anywhere in that union, and the window runs from its earliest to its latest
read. While no shard or compacted file exists, the count is labelled as this
checkout's alone; once one does, only the reads not yet folded are, on an
`unfolded:` line. Reads in a session that never folds, an unfolded
`git checkout`, and a renamed note's earlier reads are not counted. See
`docs/adr/0024-hit-counts-are-carried-in-committed-shards.md`.

`open-pr` folds for you. It probes `agtk memory hits --help` and skips the
fold when the installed `agtk` lacks it, folds before it commits the memory
changes so the shard lands in that commit, and checks that nothing under the
store root is left uncommitted before it pushes. `/memory-curate` carries no
such check.

## Retiring a label

`agtk backlog labels sync` creates and corrects the canonical `agtk:*` labels and deletes none. A
**Retired label** an earlier release used stays in the repository until a person clears it:
`agtk backlog labels --retired` lists each one with its replacement, and `agtk backlog labels sync
--full`, run at a terminal, prints a plan, asks for confirmation, moves every open issue and pull
request to the replacement label, then deletes the retired label (ADR 0034). It refuses when stdin
is not a terminal, and no skill runs it. The terminal check and the confirmation refuse every
ordinary non-interactive run (a skill, a script, CI, a Factory session) and make deleting a
deliberate act at a keyboard; they do not stop a determined wrapper that supplies a pseudo-terminal
and the `y`. The harness's permission prompt is the backstop: `Bash(agtk backlog labels sync*)`
does not match a command wrapped in another program, so in default permission mode that prompt
still catches it. A closed issue carrying the retired label loses it, and a
Factory that still applies the retired label by name fails once it is deleted.

## Cloud sessions

A **Cloud session** commits as the platform's own identity and signs through the platform's
signer. `agtk cloud init` replaces that with yours, from three environment variables:

| Variable | Effect |
|---|---|
| `AGTK_GH_USER` | git `user.name` |
| `AGTK_GH_EMAIL` | git `user.email` |
| `AGTK_SIGNING_KEY_B64` | optional base64 OpenSSH private key, no passphrase; commits and tags are signed with it |

The identity is written globally and into each checkout that has no repo-local identity of its
own; each identity variable applies on its own. With the key set, the command writes it to
`~/.ssh/agtk_signing_key` (mode 0600, in a 0700 directory), validates it, configures git to sign
commits and tags with `ssh-keygen` instead of the platform's signer, proves the setup by signing a
throwaway blob, and prints the key's fingerprint, never the key. With the key unset it touches no
signing setting and clears nothing an earlier run set; commits then show as Unverified on GitHub.

With none of the three set the command changes nothing, prints one line saying so, and exits 0.
It exports nothing to the environment and is exempt from the background update check.

The default stack's `SessionStart` hook (`cloud-init-claude-session-start`) runs
`agtk cloud init` at every session start, on startup, resume, clear and compact. A
session with none of the three variables set is left alone: the hook prints one line and exits
before it touches `PATH` or runs any `agtk` command. With one set, the hook never blocks the
session. An `agtk` that is missing is skipped silently; an `agtk`
whose `cloud init` run fails is reported in the session's context, in a `Note:` line
carrying the command's output. An `agtk` older than `cloud init` is one such failure: the `Note:`
carries its unknown-command error, because that binary sets neither identity nor signing.

The hook sets identity and signing and renders nothing. `agtk cloud init --render`, run by hand or
from a setup script, also runs `agtk render` in each checkout directly under `--render-root` (default
`/home/user`) that holds an entry manifest and a lockfile committed at `HEAD`. Only directories
directly under the root are considered. It never runs `agtk sync`, so no ref is resolved over the
network. A render refused because a hand-placed file sits at a render target is reported per
checkout; rerun `agtk render --force` in that checkout by hand.

### Environment recipe

Configure the environment, not the setup script's git commands. The platform overwrites git's
global config at every session start, so a script that runs `git config --global` at build time
does not hold; the hook reapplies the identity each session.

1. Generate a key used only for signing, with no passphrase, and register its public half on
   GitHub as a **signing** key (not an authentication key). Rotate it periodically.
2. Set three environment variables on the environment:
   - `AGTK_GH_USER` and `AGTK_GH_EMAIL`: your identity.
   - `AGTK_SIGNING_KEY_B64`: the private key, base64-encoded on one line. On Linux:
     `base64 -w0 < key`. On macOS: `base64 < key | tr -d '\n'`.
3. List only the `default.yaml` stack in the consumer repo's manifest. It brings the hook and the
   `no-attribution` stack, which switches off Claude Code's attribution lines.
4. Keep the setup script's install-agtk and `agtk render` lines, and drop its key block (the
   step that wrote `~/.ssh/commit_signing_key`). Under the default policy `.claude/` is
   gitignored, so a fresh checkout has none, and the hook cannot create the directory that holds
   it. The setup script's `agtk render` is the only render; the hook does not render. The
   script may also call `agtk cloud init --render` itself.

Whether the setup script re-runs at session start or only when the environment is built is not
verified. The recipe works when the script re-runs per session. When it runs only at build time,
the recipe works only if the session runs in the checkout the script rendered and that
checkout's gitignored `.claude/` is still there: a session on a fresh clone has no `.claude/`,
and so no hook and no identity, with nothing reporting it, until the setup script has rendered
that checkout before Claude starts. The hook renders nothing, so if the script runs only at
build time, a session on an environment built before a lockfile change runs the output rendered
at build time. After a lockfile bump, run `agtk render` in the session, or rebuild the
environment; this is harmless when the script has already re-rendered. Without a key, commits show as Unverified on GitHub.

**Limit.** The agent runs as the same user as the command, so it can read the key, from the
variable and from the file. The mitigation is blast radius, not secrecy: use a signing-only key,
registered on GitHub only as a signing key, and rotate it. See
[ADR 0027](adr/0027-cloud-init-signs-with-the-users-own-key-when-one-is-supplied.md) for the decision and the rejected alternatives.

**GitHub from a cloud session.** Some networks refuse GitHub's GraphQL and answer REST, a claude.ai
cloud session's among them. The skills read over REST for that reason. `gh issue` and `gh pr`
commands that write need GraphQL, so there the skills write through `gh api` instead, in the forms
the `git` instruction lists. No stack pre-approves `gh api`, which can write anything the token can:
an unattended cloud run needs a permission mode, chosen by whoever starts it, that allows those
calls. `reviewDecision` has no REST form, so there it is reported as unknown, never as approved.

## A caller's question and result tools

A program that starts a session can have it ask, submit its plan and report through the program's
own tools. The default stack's `caller-named-tools` instruction reads two variables:

| Variable | Holds | Goes through the tool |
|---|---|---|
| `AGTK_ASK_TOOL` | a tool's full name | every question, plan and mockup |
| `AGTK_FINISH_TOOL` | a tool's full name | the final report, once, with links to the issues the session wrote |

Each variable works on its own, and an unset one leaves its half as each skill says. The rules the
session follows are in
[the instruction](../.agentic-toolkit/catalog/instructions/caller-named-tools.md).

The instruction comes with the default stack, so a stack used without it, such as `maintenance` or
`repo-review`, does not carry it. List the default stack beside such a stack for its skills to use
the caller's tools.

- **Set them in an environment only the caller's sessions use.** Every session that reads them
  uses the tools they name, one a person started included.
- **Pass a run id in the text that starts the session**, along with any other argument the tools
  take. A session that is missing one says so and stops.
- **The question tool takes a text with options, and returns the chosen option or free text.** The
  text can be a whole plan. The answer can come later: the session ends its turn and waits for it.
- **The session writes the issues, not the caller.** Picking the option that approves a plan is
  the approval to write the issues and labels it calls for, and none is written before it. The
  session needs a login that can write them. A refused write is reported and not worked around.

The stack allows the two `printenv` commands that read the variables, and not the tools themselves:
the caller's session settings have to permit those.

## Choosing where to apply from

By default every command reads `./.agentic-toolkit/manifest.yaml`, writes
the lockfile to `./.agentic-toolkit/lock.yaml`, resolves every path the
manifest names from the current directory, and renders into it. An entry
manifest or lockfile at the repository root, outside `.agentic-toolkit/`, is not
read; see [MIGRATION.md](MIGRATION.md). Two flags
decouple *where the stack lives* from *where output lands* (they are
mutually exclusive). They are accepted after the subcommand, and only on
the commands that resolve a manifest (`init`, `lock`, `fetch`, `plan`,
`render`, `sync`, `status`, `memory` and the other manifest-reading
commands); before the subcommand they are a usage error (exit 2):

- **`--config <path>`** — point at an entry manifest elsewhere. For a
  manifest inside a `.agentic-toolkit/` directory, the paths it names
  resolve from that directory's parent and the lockfile is `lock.yaml`
  beside it. Anywhere else the paths resolve from the file's own
  directory and the lockfile is `<name>.lock.yaml` beside it (`ci.yaml` →
  `ci.lock.yaml`). Rendered output still goes to the working directory.
  This is the bare-repo + worktree workflow: run from the bare root, point
  `--config` at a worktree's `.agentic-toolkit/manifest.yaml`.

- **`--source <dir>` [`--stack <name>`]** — apply a *toolkit source tree*
  that lives elsewhere on disk (a checkout with a `.agentic-toolkit/catalog/`),
  exactly as if `agtk` were run inside it. Bare-name
  definitions resolve against `<dir>/.agentic-toolkit/catalog/`, while the lockfile and
  rendered output land in the working directory — the source tree is never
  written to. Without `--stack`, the entry is
  `<dir>/.agentic-toolkit/manifest.yaml`;
  with it, the entry is `<dir>/.agentic-toolkit/catalog/stacks/<name>.yaml`.

  ```bash
  # render this repo's `rust` stack into the current project,
  # sourcing skills/agents/hooks from a sibling checkout:
  agtk sync --source ../agentic-toolkit --stack rust
  ```

  Use this for local development of a toolkit before pushing, or to apply a
  shared toolkit checkout without going through a git URL.

- **`agtk render --with <path|URL[@ref]>`** — render a stack over the repository's own stacks and
  content for one run, without naming it in the entry manifest. `--stack` and `--source` replace
  the entry manifest's stacks; `--with` adds to them. It is repeatable, and a later `--with` beats
  an earlier one. The stack beats the repository's stacks and its local content, and every
  collision it wins is reported on stderr, together with the executable content it adds: hooks,
  MCP servers, settings and any definition carrying `hooks:`.

  ```bash
  agtk render --with ../experiments/try-this.yaml
  agtk render --with github.com/acme/stacks.git/stacks/try-this.yaml@v2
  agtk render --with github.com/acme/stacks.git#try-this.yaml
  ```

  A URL names a stack file as `<repo>.git/<path>[@ref]` or `<repo>.git#<name>[@ref]` (a name under
  the repository's catalog `stacks/`), and carries no userinfo: git supplies credentials. A URL
  given to `--with` is always resolved live, even when the lockfile pins the same URL and ref, and
  its resolved commit is printed. Every other ref reached through a `--with` stack is lock-first
  and live on a miss: a pinned ref keeps its locked commit and an unpinned one is resolved for the
  run. A ref the entry manifest composes is never resolved live.

  Only live content that runs is confirmed: the render lists the hooks, MCP servers, settings and
  `hooks:`-carrying definitions that came from a live source, with their commits, and asks
  `Proceed? [y/N]` before writing anything. `--yes` skips the question (`--yes` without `--with`
  is a usage error, exit 2). The render exits 1 and writes nothing when standard input is not a
  terminal and `--yes` is absent, when the answer is anything but `y` or `yes`, and when a fetch
  fails. A local path is a file the person named, so its own executable content is listed and not
  confirmed; the URLs it extends are live. `--dry-run` fetches and lists, never prompts and writes
  nothing.

  Neither the manifest nor the lockfile is written. The next `agtk render` without `--with`
  prunes what it added on the platforms it renders, and so does a user-level session-start render (the hook that runs
  `agtk render`) at the next session start. Until then `agtk status` reports the stack as live
  (drift) and exits non-zero, even when the stack changed no file agtk tracks: it reads the record
  from the Claude and the Codex sidecar manifests, and names a stack rendered for both platforms
  once. A platform taken out of `platforms:` is not rendered, so the stack stays live there:
  status names the platform, and putting it back and running `agtk render` removes the stack.

  A local path resolves against the working directory. The stack's filesystem is rooted at the
  nearest ancestor of the file holding `.agentic-toolkit/`, or at the file's own directory when
  none does. Bare names and `root:` resolve under that root, `./` entries resolve beside the stack
  file, and a `../` leaving the root is refused. See
  [ADR 0038](adr/0038-an-ephemeral-stack-is-resolved-live-and-beats-everything.md).

  `--with` is accepted by `render` only, and is refused beside `--stack`, beside `--source` and
  with `--scope user` (exit 2).

## User configuration

agtk's own preferences live in `${XDG_CONFIG_HOME:-~/.config}/agentic-toolkit/config.yaml`
(`AGTK_HOME` relocates agtk's directories). The file is optional, and a key the schema does not
hold is an error naming it and its line. Every key can be overridden by an `AGTK_<KEY>`
environment variable.

| Key | Default | Meaning |
|---|---|---|
| `auto_update.enabled` | `true` | check for a newer release in the background while a command runs |
| `auto_update.check_interval` | `24h` | minimum time between two background checks; at least `1h` |
| `usage.collector_port` | `43180` | the loopback port the Collector listens on, 1-65535 |
| `usage.outbox_max_bytes` | `33554432` | the most bytes of batches the Outbox holds while ingest is unreachable; `0` holds none |

The background check runs only for a release build (never a dev build), outside CI (`CI` unset),
with a terminal on stderr, with `auto_update.enabled` true and `AGTK_NO_UPDATE_CHECK` unset, and
at most once per `check_interval`. `agtk update` runs it on demand: `--check` only reports
(exit 10 when a newer release exists, 0 when up to date, 1 for a dev build), `--to <version>`
installs a named release, `--allow-downgrade` lifts the refusal of one below the highest version
applied or running, `--channel stable|beta|edge` follows a channel for one run, `-y` skips the
confirmation and `--no-completion` skips refreshing shell completion. The update library keeps its
bookkeeping in `update-state.json`.

The `agtk config` commands work on this file:

- `agtk config show` — every key, its value and where it came from (default, file or env)
- `agtk config path` — the path of the file
- `agtk config edit` — open the file in an editor
- `agtk config validate` — check the file

### The Collector

The Collector receives Claude Code's OpenTelemetry export (OTLP logs) and forwards token-usage rows
to the ingest endpoint of the stored ingest token (`agtk usage login` stores it). It listens on the
loopback port `usage.collector_port` (default `43180`) and does not authenticate its callers: anyone
on the machine can post to it.

**The `usage` stack** (`.agentic-toolkit/catalog/stacks/usage.yaml`) is how a repository adopts
collection. It renders two Claude Code hooks: at `SessionStart`, `agtk monitor start` and then
`agtk session init CLAUDE`; at `UserPromptSubmit`, `agtk session prompt`. Both are silent and never
fail a session, and the stack sets no environment variable. The session-start hook can hold a
session's start for up to 30 seconds while the Collector starts or is replaced. It is opt-in and no other stack
extends it. [Usage monitoring](USAGE-MONITORING.md) is the guide to adopting it on a developer
machine, in GitHub Actions and in a cloud container, and to what leaves the machine.

- **Fields kept.** Of each `api_request` event the Collector keeps `request_id`, `session.id`,
  `prompt.id`, `model`, the input, output, cache-read and cache-creation token counts, the event
  timestamp, `user.account_uuid`, `user.email`, `organization.id`, `agent.name`, `agent_id`,
  `skill.name` and the harness's `service.version`. It also reads `event.sequence`, to order events,
  `parent_agent_id`, to know which subagent started another, and `duration_ms`, to know when a request
  began, and sends none of the three. The
  registered project, repository, parent session and monitoring environment are added. Of
  `user_prompt`, `skill_activated`, `tool_decision`, `tool_result` and `subagent_completed` events it
  reads only ids, times and the skill name, and holds them in memory. Every other attribute is dropped
  while the record is parsed, so prompts, tool inputs and parameters, file contents and the working
  directory are never buffered or sent. Records of any other kind are counted and ignored.
- **Registered sessions only.** Only events of a session that was registered with the Collector are
  forwarded; the events of any other session are dropped and counted. `agtk session init` registers
  the session it runs in, and `agtk code-review` and `agtk memory curate` the Claude sessions they
  start (`POST /v1/sessions`), as described below. A registration holds for the key id and
  endpoint of the token the Collector runs with: a Collector started with a token of another key id
  or endpoint forwards a running session only after that session is registered again. Rows are never
  sent under another token's destination.
- **The Outbox.** Rows wait in an on-disk Outbox bounded by `usage.outbox_max_bytes` and are sent in
  the background. A full Outbox drops its oldest rows and counts them. With `0` the Outbox holds
  nothing, and each export is forwarded before the Collector replies, except the held rows of a
  session waiting for its parent.

#### Turning telemetry on

`agtk monitor init` makes every Claude Code session started afterwards on the machine or container
send its log events to the Collector. Run it after `agtk sync` and before Claude starts, as
`agtk sync && agtk monitor init` in a shell, a cloud setup script or a CI job. A session already
running keeps its old settings. The command needs no ingest token and no Collector, and starts
neither.

It needs **Claude Code 2.1.217 or newer**. With an older version, the logs, the full text of commands
and any token written inline included, can go through a configured proxy, and OTLP headers an
administrator sets in Claude Code's managed settings can go to the Collector's port with the logs.
`agtk` sees neither managed settings nor the proxy they set, so every run of the command reads
`claude --version`, whether or not a proxy is set, and for an older version it writes nothing and
exits 1. Update Claude Code to proceed.

The version is that of the `claude` on `PATH`. When it cannot be read, as before Claude Code is
installed, the command sets the variables, exits 0 and says in its output that the version was not
checked. A different, older version run later is not covered.

It sets six variables under `env` in Claude Code's user settings file, `settings.json` in the
directory `CLAUDE_CONFIG_DIR` names, else in `~/.claude`:

| Variable | Value |
|---|---|
| `CLAUDE_CODE_ENABLE_TELEMETRY` | `1` |
| `OTEL_LOGS_EXPORTER` | `otlp` |
| `OTEL_EXPORTER_OTLP_LOGS_PROTOCOL` | `http/json` |
| `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` | `http://127.0.0.1:<usage.collector_port>/v1/logs` |
| `OTEL_LOGS_EXPORT_INTERVAL` | `1000` |
| `OTEL_LOG_TOOL_DETAILS` | `1` |

The settings are the user's, so telemetry is on for every repository; the Collector still forwards
only registered sessions. With no Collector listening, sessions work as usual and their events are
lost.

- **After a port change**, run it again: the endpoint holds the port.
- **A user-scope render** of a setting with `env` removes these variables until `agtk monitor init`
  runs again.
- **To turn telemetry off**, delete the six variables from the file's `env`.
- **Logs that already go off the machine**, or to any other address than the one below, are left
  alone. When `OTEL_LOGS_EXPORTER`,
  `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT` or `OTEL_EXPORTER_OTLP_LOGS_PROTOCOL` is set, in the file's
  `env` or in the command's environment, and the logs endpoint of that same source is not
  `http://127.0.0.1:<any port>/v1/logs`, the command writes nothing and exits 1. It names the
  variable and where it is set, never its value. An empty value counts as unset. Managed settings are
  not read. They outrank these variables, and a logs destination they set receives the tool details
  too.
- **OTLP headers** stop the command. When `OTEL_EXPORTER_OTLP_HEADERS` or
  `OTEL_EXPORTER_OTLP_LOGS_HEADERS` is set, in the file's `env` or in the command's environment, the
  headers, which often hold a vendor's key, would be sent to the Collector's port with the logs. The
  command writes nothing and exits 1, naming the variable and where it is set, never its value. An
  empty value counts as unset. The same holds for the `otelHeadersHelper` setting, a script whose
  output Claude Code adds as headers; it is read from the user settings file only, and `null` or
  `""` counts as unset. If you set OTLP headers for your own export, you cannot use
  `agtk monitor init` until you remove them.
- **Tool details switched off** stay off. When `OTEL_LOG_TOOL_DETAILS`, the file's value or else the
  environment's, is set to something other than `1`, `true`, `yes` or `on` (any case), the command
  writes nothing and exits 1. It names the variable and where it is set, never its value. An empty
  value counts as unset. Remove the variable or set it to `1` to proceed.
- **Traces you already export** stop the command until you opt in. When neither the file's `env` nor
  the environment sets `OTEL_LOG_TOOL_DETAILS`, and `OTEL_TRACES_EXPORTER`, the file's value or else
  the environment's, is set to something other than `none` (any case), turning tool details on would
  add tool inputs, such as command text, to those traces. The command writes nothing and exits 1,
  naming the variable and where it is set, never its value. An empty value counts as unset. Set
  `OTEL_LOG_TOOL_DETAILS` to `1` to proceed.
- **Detailed beta tracing you already have on** stops the command until you opt in. When neither
  sets `OTEL_LOG_TOOL_DETAILS`, `ENABLE_BETA_TRACING_DETAILED` is `1`, `true`, `yes` or `on` (any
  case) and `BETA_TRACING_ENDPOINT` is set, each the file's value or else the environment's, turning
  tool details on would send tool inputs, such as command text, to that endpoint, even with
  `OTEL_TRACES_EXPORTER=none`. The command writes nothing and exits 1, naming
  `BETA_TRACING_ENDPOINT` and where it is set, never its value. Set `OTEL_LOG_TOOL_DETAILS` to `1`
  to proceed.
- **A loopback endpoint on another port** is not left alone. An
  `http://127.0.0.1:<any port>/v1/logs` endpoint is replaced, with the exporter and protocol beside
  it, even when it is an OpenTelemetry collector of your own, which then receives no more logs.
- **Every replaced value is named.** Another value of any of the six in the file that is not refused
  is replaced, and the output names the variable with the value it had, so it can be put back. When
  the file has none and the environment holds another value, the file's overrides it and the output
  names that too.
- **Traces and metrics you export yourself** keep their destination, but once the command succeeds
  telemetry is on for them.
  `OTEL_LOG_TOOL_DETAILS=1` adds tool inputs to trace spans (the full text of Bash commands, any token
  written inline included). In metrics it only puts real agent, skill, plugin and MCP names in place
  of placeholders.
- **Detailed beta tracing** sends logs to `BETA_TRACING_ENDPOINT` instead, tool inputs included, so
  the Collector gets none and no usage is collected while it is active. Claude Code activates it when
  `ENABLE_BETA_TRACING_DETAILED` is on and that endpoint is set.

The output says on every run that telemetry is on for your own traces and metrics, that logs and
traces carry tool inputs, and that detailed beta tracing moves the logs, which it still does when the
command succeeds with beta tracing on because you set `OTEL_LOG_TOOL_DETAILS` to `1`. The command
does not detect metrics exporters, so check those against your own setup.

Every other setting keeps its value, and nothing is written when the six already hold theirs. A write
sorts the keys and indents the file anew, so the first one can show as a whole-file diff where the
file is under version control. A symlink stays one and an existing file keeps its mode; a new file is
`0600`. The command prints one line on stdout and exits 0 when the variables are set, 1 when it
refuses or fails (a file that is not a JSON object, an `env` that is not one, a symlink that points at
nothing, a failed write) and 2 on a usage error.

#### How a row gets its skill

A row's `prompt_id` is the prompt its work belongs to, which can differ from the transcript's. A
`skill.name` on the request is kept as it is. A row without one takes the latest skill its agent had
activated when the request began, so the request that chose a skill does not count to it; the main
agent's skills last for their prompt. A request without `duration_ms` is placed at its end.
Activations are named only when the harness runs with `OTEL_LOG_TOOL_DETAILS=1`.

Work belongs to whoever started it. A subagent's rows take the prompt of the agent that started it,
main agent or subagent, as of the moment the subagent's first request began, and so on back. They take
that agent's skill too, unless the subagent had activated one itself. A prompt or skill that arrives while
that request runs did not start the subagent. A finished subagent that is sent a new message runs again:
the rows of that run take the prompt and skill of what continued it, and those of earlier runs stay as
they are. A `subagent_completed` event ends a run.

- **Submitted prompts.** `POST /v1/prompts` with `session_id` and `prompt_id` reports a prompt when it
  is submitted, before its first request begins. A `tool_use_id` beside them says the prompt is a wake-up:
  it was written because background work started by that tool use finished. Its rows then count to the
  prompt and skill of the agent that started the work, as of that call. A skill activated after the wake-up
  is used before that one. Without a `tool_use_id` the prompt is not a wake-up and keeps its own work. The
  first report of a prompt id is final, so work that finishes while a prompt runs and is reported under
  that prompt's id changes nothing.
- **Parent sessions.** A registration with a `parent_session_id` and `"await_parent": true` makes the
  Collector hold the session's rows in memory for ten seconds, answering each export at once, and
  then send them with the parent's prompt and skill (`parent_prompt_id`, `parent_skill`) as of
  `started_at`, an RFC 3339 time. Without one, or with one in the future, they are those as of the
  registration. When the Collector does not know what the parent was doing then, both are null.
  Registering the session again without `await_parent`, as its own `agtk session init` hook does,
  changes neither unless it names another parent. `agtk monitor stop` sends what is held, and rows that can be neither held in the
  Outbox nor sent are counted as lost.

`agtk session prompt` reports submitted prompts, and the runs `agtk` starts ask to wait for their parent, both
as described below.
[ADR 0070](adr/0070-the-collector-relabels-rows-the-harness-left-without-their-skill.md) gives the
reasons. The limits:

- Work after a wake-up that is not reported is unattributed.
- When the report of a typed prompt never arrived, background work that finishes while the prompt runs
  counts as its first report, and the prompt's rows count to what started that work.
- A message typed while a wake-up runs shares the wake-up's prompt id, so its work counts to what started
  the wake-up.
- A logs export interval above ten seconds leaves the sessions waiting for their parent unattributed.
- A Collector that is killed loses up to ten seconds of held rows. One that restarts forgets prompts,
  skills and parent stamps: a running session's rows gain no skill until its next prompt, and a
  session that was waiting for its parent stays without one.
- A prompt or skill that arrives in the milliseconds between a subagent's launch and its first request
  counts as what started it. For a request without `duration_ms`, that lasts until the request ends.
- When a `subagent_completed` event was not received, the work of a continued subagent stays on the prompt
  and skill of the run before.
- A session started by a subagent is stamped as if the main agent had started it at that time: its
  registration names no agent.
- When a person asks for two skills in one prompt, the second counts as nested in the first.

`agtk session init <source> [id]` sets `AGTK_SESSION_ID` in a session's own environment and
registers the session with the Collector. `<source>` is spelt exactly:

| Source | Id, when none is given | How the variable is set |
|---|---|---|
| `CLAUDE` | `session_id` of the session-start hook's JSON on stdin | an `export` line appended to the file `CLAUDE_ENV_FILE` names |
| `GHA` | `GITHUB_RUN_ID` | a line appended to the file `GITHUB_ENV` names |
| `SHELL` | a new random id | an `export` line printed, for `eval "$(agtk session init SHELL)"` |

An `id` given wins over the source's own, and stdin is then not read. An id is 1 to 200 of the
characters `A-Z a-z 0-9 . _ : -`. `CLAUDE` and `GHA` print nothing on stdout. The registration holds
the working directory (for `CLAUDE`, `CLAUDE_PROJECT_DIR` or else the hook input's `cwd`),
`AGTK_PROJECT` when set and the monitoring environment: `AGTK_MONITORING_ENVIRONMENT` when set, else
`GHA` when `GITHUB_ACTIONS` is `true`, else `CLAUDE_CLOUD` when `CLAUDE_CODE_REMOTE` is `true`, else
`LOCAL`. A `CLAUDE` session started where `AGTK_SESSION_ID` holds another id records it as its
parent; `GHA` and `SHELL` record none. Registering a session again without a parent keeps the one it
has. A `GHA` or `SHELL` id matches no Claude event, so its registration measures nothing by itself:
a Claude session started there registers through its own `CLAUDE` run and names it as the parent.

With no Collector running nothing is sent or printed. A failed registration, or a `config.yaml` that
does not load, prints one line on stderr and does not change the exit code. The command exits 0 when
the variable is set, 1 when it is not (a variable the source needs is unset, the hook input cannot be
read, the source's id is not valid or the file cannot be written) and 2 for an unknown source, an
invalid `id` or a wrong number of arguments.

Each Claude session that `agtk code-review run` (with or without `--pr`), `agtk code-review loop run`
or `agtk memory curate` starts gets its own id, passed as `--session-id` and `AGTK_SESSION_ID`, only
when `agtk` itself has a non-blank `AGTK_SESSION_ID`. A run from a plain terminal is therefore not
measured, unless the terminal ran `eval "$(agtk session init SHELL)"`. The session is registered as a
child of the one in `AGTK_SESSION_ID`, with the directory `agtk` works in, `AGTK_PROJECT` when set and
the monitoring environment, resolved as `agtk session init` resolves it. The registration also
holds the time the command started as `started_at`, so a run a panel launches later still counts to the
prompt and skill the command was started from. It asks to wait for its parent only when `CLAUDE_CODE_SESSION_ID` equals `AGTK_SESSION_ID`, which says the parent
is a Claude Code session. A registered session exports its logs to the Collector instead of any logs
backend the shell names, so that backend receives none of that run's log events, and the Collector
keeps only the usage fields. A run started without `AGTK_SESSION_ID`, or with no Collector running,
keeps the shell's logs settings. Its metrics and traces are left as the shell has them when it
already enables Claude Code telemetry, and stay off otherwise. A registered run
gets none of the headers the shell exports for its logs or for every signal, so none reaches the
Collector. A shell that already enables Claude Code telemetry and sets `OTEL_EXPORTER_OTLP_HEADERS` needs
them for its own backend, so a run started there is not registered or measured, and all its telemetry
goes where the shell sends it. Leave the variables `agtk` sets alone: telemetry
you send to another host is yours to secure.

A run is measured only with Claude Code 2.1.217 or later. Older versions send the Collector the
OpenTelemetry headers an administrator sets in Claude Code's managed settings, and those before 2.1.191
send the logs, your account email included, through a proxy where one is set. So `agtk` reads
`claude --version` before each run, in the directory the run starts in. Where managed settings send
telemetry to a backend of their own, the logs go there and the run is not measured. A run with an older version, or
one that cannot be read, goes ahead unregistered with the shell's own telemetry settings, and nothing is
printed.

With no Collector running, or a registration that fails
or is not done within five seconds, the run goes ahead unregistered and nothing is printed. Codex
runs are neither registered nor changed.

`agtk session prompt` reports every submitted prompt. It is for Claude Code's `UserPromptSubmit`
hook, which the `usage` stack renders. It reads the hook's JSON on stdin and sends the
Collector the session id and prompt id, and the tool use id when the prompt is a wake-up: one that starts
with `<task-notification>` and has a `<tool-use-id>` right after its task id. It waits at most one second. The prompt's text is
not sent, and input without both ids sends nothing. It works with or without `AGTK_SESSION_ID`, prints
nothing and exits 0 whether or not anything was sent (2 for an unknown flag or an argument).

`agtk monitor start` starts one detached Collector per machine or container, on `usage.collector_port`,
and waits until it answers. It needs an ingest token and refuses to start without one: run
`agtk usage login` first. When a Collector of this agtk version already serves the port it prints
`already running` and does nothing; a Collector of another version, or one sending with a different ingest token, is stopped and replaced. It exits
1 when the port is held by another program, the Collector does not start or another start or stop
holds the lock. The Collector reads `usage.outbox_max_bytes` and `usage.request_timeout` when it
starts, and `agtk monitor start` prints `already running` for a running Collector of the same version
and token, so a change to either takes effect after `agtk monitor stop` and a new start.
The Collector runs with a restricted environment: `HOME`, `PATH`, `TMPDIR`, `XDG_CONFIG_HOME`,
`XDG_STATE_HOME`, `AGTK_HOME`, the proxy variables, `SSL_CERT_FILE`, `SSL_CERT_DIR` and every
`AGTK_USAGE_*` variable reach it, and nothing else in the starting shell does, `GH_TOKEN` included.
`agtk monitor stop` signals the Collector, waits for the exports being received to be answered, for
held rows to be sent or staged in the Outbox and for the process to exit, and succeeds when none is
running. Rows held in the Outbox and not yet sent stay
on disk; the next Collector whose ingest token has the same key id and endpoint sends them, and rows
held for another token stay until such a Collector runs or the Outbox bound displaces them; a container or job discarded after stop sets
`usage.outbox_max_bytes` to `0`. `agtk usage logout` does not stop a running Collector, which keeps
sending with the token it loaded until `agtk monitor stop`. Both keep their files in
the usage state directory, `${XDG_STATE_HOME:-~/.local/state}/agentic-toolkit/usage`:
`collector.pid`, `collector.log`, `collector.lock`, which the Collector holds while it runs, and
`monitor.lock`, which keeps concurrent starts and stops from racing.

#### When a session shows no data

Run `agtk monitor status` first. It prints, one fact a line, whether a Collector listens on the port,
its version and Outbox bound, the ingest token's key id, state and expiry, what the Outbox holds, the
registered sessions seen in the last 24 hours, the last successful and last failed forward, and the
rows dropped, lost and rejected by the ingest service and the events dropped and ignored, as totals
since the usage state directory was created. Ignored events are those the Collector does not read, so
a large number is normal. The last forwards shown are those of the running Collector's ingest token,
or of this shell's when no Collector runs; forwards recorded without naming a token, as by an older
Collector, are shown too. Then come the problems and warnings, each with its next step, and a
one-line verdict. A **problem** means collection does not work and needs a person; a **warning** does
not change the exit code.

| Seen | Verdict | Next step |
|---|---|---|
| no Collector listens | problem | `agtk monitor start` |
| another program holds the port | problem | set `usage.collector_port` to another port, then `agtk monitor start` |
| the listener did not identify itself in time | problem | run it again; if it stays so, change the port |
| the Collector on the port is not the one this usage state directory records, as when it was started under another `XDG_STATE_HOME` | problem | run it from the shell whose state directory started that Collector, or set `usage.collector_port` to another port, then `agtk monitor start`; until then the sessions, held rows, last forwards and totals here are not judged |
| no ingest token here and no Collector | problem | `agtk usage login`, then `agtk monitor start` |
| the token is malformed, or its file is readable by others, is not a regular file or cannot be opened | problem | `agtk usage login` |
| the ingest service refuses the token, or it is revoked | problem | `agtk usage login`, then `agtk monitor start` |
| the ingest service cannot be reached, or the endpoint is wrong | problem | what the printed reason says |
| the Collector sends with another ingest token than this shell's | problem | `agtk monitor start`, run with this token from the shell whose state directory started that Collector when this one does not record it |
| no token here and the Collector's last forward failed | problem | what the recorded reason says |
| no token here and the Collector's last forward worked, or none was tried | healthy | none; the output says the token was not checked here |
| the last forward failed while the service accepts the token | warning | rows held for this token are sent again once a forward succeeds, not those held for another; rows exported at an Outbox bound of 0 are not sent again; if it keeps failing while a Collector runs, `agtk monitor stop`, then `agtk monitor start` from this shell, as the Collector keeps the proxy and CA settings of the shell that started it |
| rows held for another ingest token than the Collector's, or than this shell's when no Collector runs | warning | only a Collector whose token has the same key id and endpoint sends them; otherwise they stay until the Outbox bound displaces them, or, with a bound of 0, which displaces nothing, until such a Collector runs |
| a Claude Code session with no telemetry yet | warning | `agtk monitor init`; a session before its first prompt looks the same |
| a session registered under another ingest token | warning | resume it or run `/clear` |
| the token is expiring | warning | `agtk usage login`, then `agtk monitor start` |
| the ingest service rejected rows | warning | they are not sent again; the reasons are in `rejected.log` in the usage state directory |
| a state file the Collector moved aside (`*.corrupt-<n>`) | warning | rows in a moved Outbox batch are not sent; agtk never deletes the file, so the warning stays until you do |
| rows dropped or lost, events of unregistered sessions, an unreadable state file, a Collector of another version or Outbox bound | warning | printed with each |

When the token is set in the environment, the advice to log in also says to unset it, since it wins
over the saved one.

It takes no lock and changes nothing in the usage state directory, which it does not create. With a
token, it asks the ingest service about it by sending an empty batch, which stores nothing, to the
endpoint the token names, within `usage.request_timeout`. A shell with no token, as when a CI job
gives it only to the step that starts the Collector, is judged by the Collector's last forward. It
prints no token secret, email address, account id or working directory.

It exits 0 when collection works, with or without warnings, 1 when the status could not be worked out
(a `config.yaml` that does not load names its key), 2 on a usage error and 8 when a problem is listed,
after the whole report.

`agtk version` prints the version and build information; `agtk --version` is a usage error.

Usage errors (a flag that does not parse, the wrong number of arguments) exit 2 on every command
but `guard footers`, which exits 2 on purpose so a hook blocks (ADR 0036). A command that fails
with empty standard output did not start.

## Recipes

### Recipe 1 — compose a single shared stack

You only want what a published stack already gives you:

```yaml
stacks:
  - github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/default.yaml@main
```

### Recipe 2 — compose two shared stacks

```yaml
stacks:
  - github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/default.yaml@main
  - github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/repo-review.yaml@main
```

Later entries win on conflicts, so layer narrower/opinionated stacks
after broader ones.

### Recipe 3 — add specific definitions from another repo

You like the toolkit's `default` stack, and want to add the `use-gt`
skill and the `worktree-per-session` rule from `pedromvgomes/gt`. An entry
manifest has no per-category lists of its own — `stacks:` only composes
whole stacks — so name the one-off entries in a small local stack instead:

```yaml
# .agentic-toolkit/catalog/stacks/extras.yaml
skills:
  - github.com/pedromvgomes/gt.git/.agentic-toolkit/catalog/skills/use-gt@main
rules:
  - github.com/pedromvgomes/gt.git/.agentic-toolkit/catalog/rules/worktree-per-session.md@main
```

```yaml
# .agentic-toolkit/manifest.yaml
stacks:
  - github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/default.yaml@main
  - ./.agentic-toolkit/catalog/stacks/extras.yaml
```

No need to publish `extras.yaml` anywhere else — a local `./path`
stack is enough to carry a handful of definitions you only need in this
repo.

### Recipe 4 — keep your own definitions in this repo

You have project-local skills you don't want to publish anywhere. Drop
them under `<root>/<category>/` (default root `.agentic-toolkit/definitions`) and they render
without being listed anywhere:

```
.agentic-toolkit/definitions/skills/code-review-style/SKILL.md
.agentic-toolkit/definitions/skills/perf-profiler/SKILL.md
.agentic-toolkit/definitions/rules/no-experimental-apis.md
```

```yaml
# .agentic-toolkit/manifest.yaml
stacks:
  - github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/default.yaml@main
```

Local skills follow the same bundle layout as published ones
(`<dir>/SKILL.md` with companion files alongside; a companion that is
executable renders executable, and `agtk status` does not notice a later
manual `chmod`). You pick the folder
under `.agentic-toolkit/definitions/skills/` — there's no further naming step.

A companion file inside a skill or agent bundle may be a relative symbolic
link to a regular file elsewhere in the same repository, such as a sibling
skill's reference file: the render copies the file it names, as a regular
file. Every other link fails the render, for a local bundle and a fetched one
alike, because a link copies whatever it points at into the rendered tree: a
link with an absolute target, one whose target leaves the repository, a link
to a directory (so a linked subdirectory too), a dangling link, a chain of
more than eight links, or a cycle. The bundle directory itself must not be a
link. A link is resolved by its text, joined to the directory holding it, so
`..` in a target cannot climb out through another link.

If you'd rather keep your own content somewhere other than `.agentic-toolkit/definitions/`, set
`root`:

```yaml
root: ./internal-toolkit
stacks:
  - github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/default.yaml@main
```

and drop content under `./internal-toolkit/skills/`,
`./internal-toolkit/rules/`, and so on instead.

### Recipe 5 — compose several stacks

Once you're pulling in more than one thing, list them all under `stacks:`:

```yaml
# .agentic-toolkit/manifest.yaml
stacks:
  - ./.agentic-toolkit/catalog/stacks/default.yaml
  - ./.agentic-toolkit/catalog/stacks/serena.yaml
  - ./.agentic-toolkit/catalog/stacks/rtk.yaml
```

Each entry is a stack file with the shape described in **Stack fields**
above — it can `extends:` further, define its own `root`, and add its own
per-category entries.

### Recipe 6 — suppress attribution

The `no-attribution` stack lists the `no-attribution` setting, which renders
`attribution: {commit: "", pr: "", sessionUrl: false}` into
`.claude/settings.json` so Claude Code adds no `Co-Authored-By` trailer, "Generated with"
line or session link to commits and pull requests, in cloud and local sessions alike.

The default stack extends it, so a consumer on the default stack already has it. To adopt it
without the default stack, list it like any other stack:

```yaml
stacks:
  - github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/no-attribution.yaml@main
```

The setting carries `platforms: [claude]`, so the `codex` platform renders nothing for it.

Limits of the stack:

- **Scope precedence.** `attribution` lands in the project-scope `.claude/settings.json`. A
  higher-precedence scope (managed settings, for one) that sets its own `attribution` overrides
  it. Whether a cloud platform sets one is not verified.
- **Rendering is a prerequisite.** A fresh cloud checkout has no rendered `.claude/` until
  something runs `agtk render`, so the stack alone does not cover a cloud session that has not
  rendered. A local checkout that has rendered once is covered.
- **GitHub MCP tools.** Comments and reviews posted through the GitHub MCP tools get a
  "Generated by Claude Code" footer that no documented setting removes. This rests on a single
  issue-tracker report (claude-code issue 62791), not on the settings reference. The
  `no-authoring-footers` PreToolUse hook matches Bash only, so it cannot stop a footer the MCP
  server appends.
- **No validation of settings keys.** The Claude adapter copies settings keys verbatim, so an
  `attribution` of the wrong shape renders without error and has no effect.

### Recipe 7 — keep a session's output small

The `lean` stack lists three definitions. The `write-less-code` instruction renders into
`CLAUDE.md` (and `AGENTS.md` on the `codex` platform) and tells the agent to take the first
option that fully works (nothing, the existing code, the standard library, an installed
dependency, one line) before writing new code. The `proportionate-defenses` instruction renders
beside it and tells the agent to add a guard only where whoever can write the input would gain
from the failure, to decide who writes a value by its contents rather than its channel, and to
fix a review finding through the mechanism the repository already has for its concern, never by
removing the behaviour. The stack also lists the `proportionate-defenses` review note, which
holds a review to the same rule. The `output-style-concise` setting renders
`outputStyle: Concise` into `.claude/settings.json`, which selects Claude Code's built-in
Concise style: replies lead with the result and skip preamble, narration and recaps.

The default stack extends it, so a consumer on the default stack already has all three. To adopt it
without the default stack, list it like any other stack:

```yaml
stacks:
  - github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/lean.yaml@main
```

The setting carries `platforms: [claude]`, so the `codex` platform renders nothing for it; the
instructions reach both platforms.

To keep your own choice:

- **A different output style.** Set `outputStyle` in a settings definition of your own: your
  entry manifest's definitions sort after every stack, so yours wins. Or set it in
  `.claude/settings.local.json`, which `agtk render` never reads or writes.
- **No instruction.** Shadow `write-less-code` or `proportionate-defenses` with an instruction
  of your own under your convention root. A same-named definition there replaces the stack's.
  It does not reach reviews: the stack's `proportionate-defenses` review note includes the
  stack's own instruction. To change what a review holds a change to as well, add a repo review
  note of that name under `.agentic-toolkit/code-review/notes/`, which replaces the stack's
  note (see [Notes a stack carries](#notes-a-stack-carries)).
- **Neither.** List the stacks you want instead of the default stack. There is no syntax that
  excludes one definition from a stack.

Limits of the stack:

- **A hand-written `outputStyle` is overwritten.** Once a definition owns the key, `agtk render`
  replaces a value you typed into `.claude/settings.json` on every render. If you later stop
  rendering the setting, the key is removed rather than restored to what you had.
- **The shared selection changes, not your style files.** The lean stack writes `Concise` as
  the project's selection in `.claude/settings.json`. A custom style selected there, or in
  your user-level `~/.claude/settings.json` (project settings outrank user settings), stops
  being the active style, and with it any instructions the style carries, such as a
  confirmation before changes to shared systems. A selection in `.claude/settings.local.json`
  has higher precedence and stays in effect, and the style file itself is untouched. A project
  that relies on a style selected in `settings.json` sets `outputStyle` in a settings
  definition of its own, as above.
- **Codex's instruction budget.** Codex reads project guidance only up to a configured byte cap
  across the files it loads. The instruction adds about 1.8 KB to the root `AGENTS.md`, so a
  root file already near the cap can push nested `AGENTS.md` files out of a session.
- **Claude Code version.** The Concise style exists from Claude Code 2.1.237. What an older
  build does with an unknown `outputStyle` value is not documented.
- **Subagents.** Output styles apply to the main conversation and to forks, not to other
  subagents. Subagents that load `CLAUDE.md` follow the instruction; the built-in Explore, Plan
  and web-fetch agents do not load it.
- **Instructions are followed, not enforced.** Neither the instruction nor the output style is a
  guarantee, and Claude Code's documentation ranks neither above the other.
- **No validation of settings keys.** An `outputStyle` that names no style renders without error.

## Common pitfalls

- **Wrong path.** It's `.agentic-toolkit/manifest.yaml`, with a leading
  dot on the directory and `.yaml` (not `.yml`). The lockfile is
  `.agentic-toolkit/lock.yaml`.
- **Forgetting `.git/`.** External URL entries **must** include `.git/`
  as the boundary between the repo URL and the in-repo path. Without
  it, the resolver can't locate the bundle/file. The catalog form
  `repo.git#name` is the one exception, and it needs a name after the
  `#`: `repo.git` alone, `repo.git@v1`, `host/owner/repo#name` and the
  YAML space form `repo.git #name` (a comment to YAML) are all refused.
- **Bare name in `extends:`/`stacks:`.** Bare names only resolve to
  definitions inside a stack's per-category lists, not to stacks
  themselves. Stack imports must use a URL or `./path`.
- **Old-format config.** If you see a `legacy_config` parse error
  pointing at `source:` / `presets:` / `externals:` — that's the
  v1 schema. See [MIGRATION.md](MIGRATION.md) for the upgrade path.
- **Skipping the lockfile.** `agtk plan`, `agtk render`, and `agtk
  fetch` all refuse to run without `.agentic-toolkit/lock.yaml`. Run
  `agtk lock` first (or use `agtk sync`).
- **A stack that is gone.** When a source repository no longer has a
  stack at the path your manifest names, `agtk lock`, `agtk lock
  --frozen`, and `agtk sync` when it re-locks, exit 1 with `failed to
  parse stack manifest` and `no such file or directory` for the stack's
  path. `agtk bump check` exits 1 and reports the pin with status
  `error` once a version it compares lacks the stack.
  Neither the lockfile nor rendered output is written. A
  manifest on a branch such as `@main` meets this without a change of
  its own. Take the line out of the manifest and run `agtk sync`, which
  also removes from `.claude/settings.json` the hooks the stack had put
  there. Until then, `agtk render`, and `agtk sync` with an unchanged
  manifest, keep using the locked version.
