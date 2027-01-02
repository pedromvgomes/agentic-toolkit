# Reference: adding and importing definitions

Procedures for the three jobs this skill covers — adding your own definition, importing someone
else's, authoring a local stack — plus the collision rules that decide what actually renders.

`docs/CONSUMER-GUIDE.md` in the agentic-toolkit repo is the wider document (rendering targets,
memory configuration, `--config`/`--source`); this file is scoped to changing what a consumer
repo ships.

## 1. Add your own definition (convention scan)

Drop the file under `<root>/<category>/` and run `agtk render`. Nothing names it anywhere:
`root:` defaults to `.agentic-toolkit/definitions`, and each category has one fixed directory under it.

| Category | Path under `<root>/` | Shape |
|---|---|---|
| skill | `skills/<name>/SKILL.md` | one subdirectory per skill; companion files sit beside `SKILL.md` |
| agent | `agents/<name>/AGENT.md` | one subdirectory per agent |
| rule | `rules/<name>.md` | flat `*.md` |
| instruction | `instructions/<name>.md` | flat `*.md` |
| command | `commands/<name>.md`, nested allowed | `*.md` at any depth; nesting becomes namespacing |
| hook | `hooks/<name>.yaml` | flat `*.yaml` / `*.yml` |
| mcp | `mcp/<name>.yaml` | flat `*.yaml` / `*.yml` |
| setting | `settings/<name>.yaml` | flat `*.yaml` / `*.yml` |
| workflow | `workflows/<id>.yaml` | flat `*.yaml` / `*.yml`; hatua's format, renders nothing |

```
.agentic-toolkit/definitions/
├── skills/code-review-style/SKILL.md      # skill "code-review-style"
├── skills/code-review-style/checklist.md  # companion, copied verbatim, execute bit included
├── agents/perf-profiler/AGENT.md          # agent "perf-profiler"
├── rules/no-experimental-apis.md          # rule "no-experimental-apis"
├── instructions/house-style.md            # instruction "house-style"
├── commands/db/reset.md                   # command "db/reset" → /db:reset on Claude
├── hooks/log-tools.yaml
├── mcp/context7.yaml
├── settings/deny-dangerous-shell.yaml
└── workflows/release.yaml                 # workflow "release"; renders nothing
```

A companion inside a skill or agent bundle may be a relative symbolic link to a regular file elsewhere in the same repository (a sibling skill's reference file, say): the render copies that file, execute bit included. Every other link fails the render, local or fetched: an absolute target, a target outside the repository, a link to a directory, a dangling link, a chain of more than eight links or a cycle. The bundle directory itself must not be a link.

Anything the shape does not cover is ignored, not failed — a `README.md` beside the hooks is not
a broken definition. A skill or agent is a *directory*; a loose `.agentic-toolkit/definitions/skills/foo.md` is
invisible to the scan.

A workflow definition renders nothing on any platform. Read it with `agtk workflow show <id> --json`
(`agtk workflow schema` prints the shape of that output). A stack file may list `workflows:`; an
entry manifest does not, and finds its own by scanning `<root>/workflows/`. An older `agtk`
rejects a stack's unknown `workflows:` key with `unknown_field`.

### Names

For a skill or an agent, the name is the directory name, and a `name:` in frontmatter must equal
it. For the file-shaped categories, a `name:` in frontmatter wins and the filename is only the
fallback — so `.agentic-toolkit/definitions/instructions/style.md` declaring `name: house-style` renders as the
instruction `house-style`.

### What is and is not an error

- **A missing category directory is an empty one.** You do not create eight empty directories to
  use the ninth.
- **A missing explicit `context:` file is a hard error.** `context:` names one file of free-form
  repo prose (rendered as the instruction `context`); naming a file this repo does not have fails
  the resolve. Left unset it defaults to `.agentic-toolkit/repo.md`, and an absent default is fine.
- **Two files in one scanned category declaring the same `name:` is a hard error**, naming both
  files. Which one you meant is not knowable, and dropping one silently would render an
  incomplete repo. Every category is still scanned and every file still parsed, so one run
  reports all of the problems at once.

## 2. Import specific definitions from another repo

An entry manifest has no per-category lists, so one-off imports go through a small local stack:

```yaml
# .agentic-toolkit/catalog/stacks/extras.yaml
skills:
  - github.com/pedromvgomes/gt.git/.agentic-toolkit/catalog/skills/use-gt@main
rules:
  - github.com/pedromvgomes/gt.git/.agentic-toolkit/catalog/rules/worktree-per-session.md@main
mcp:
  - github.com/someorg/tools.git/.agentic-toolkit/catalog/mcp/sentry.yaml@v1.2.0
```

```yaml
# .agentic-toolkit/manifest.yaml — its ./paths are relative to the repo root
stacks:
  - github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/default.yaml@main
  - ./.agentic-toolkit/catalog/stacks/extras.yaml
```

Then `agtk lock && agtk render` (or `agtk sync`) — the URL entries need pins. `agtk sync`
re-locks when the entry manifest, or a local stack it composes, has changed since it was locked.
With `--dry-run` it previews that lockfile write and leaves the file alone, though it still
resolves refs and fills the cache.

URL entries must contain `.git/` as the boundary between the repo URL and the in-repo path, and
the in-repo path points at the *file* for a file-shaped category and at the *bundle directory*
for a skill or an agent. `@ref` is optional; see the gotchas on empty refs and pins below.

A repo that publishes a catalog also has a short form, `owner/repo.git#<name>[@ref]`, which expands
to `<repo>.git/.agentic-toolkit/catalog/<category dir>/<name>` with the category directory taken
from the list the entry sits in (`stacks/` under `extends:`/`stacks:`, `skills/` under `skills:`,
and so on). It shares the long form's pin. `#` is the catalog mark only in an entry that is neither
a local path nor a long form with `.git/` before the `#`; those two take a `#` as part of the path.
Anywhere else `#` needs a repo URL ending in `.git` and a name after it; `repo.git` alone,
`repo.git@v1`, `host/owner/repo#x` and the space form `repo.git #x` (a YAML comment) are refused:

```yaml
stacks:
  - github.com/pedromvgomes/agentic-toolkit.git#default.yaml@main
```

To take a whole published stack instead, name it directly under `stacks:` — entries there are
applied in order and later ones win.

**A skill that needs files outside its own directory** (its references name `shared/…`, which
sits at its repo root) takes a mapping entry in place of the string:

```yaml
skills:
  - ref: github.com/penpot/penpot-ai-kit.git/skills/penpot-build-screen@v0.7.0
    actions:
      - copy: { from: $SOURCE/shared, to: $TARGET/shared }
```

`$SOURCE` is the source repo at its pinned commit and `$TARGET` the skill's rendered directory.
`copy` is the only action, `..` and absolute paths are refused, and nothing is overwritten. A
skill imported by URL keeps frontmatter keys agtk does not model (`claude` renders them back,
`codex` reports them dropped); a skill in your own repo rejects them. Never edit a vendored skill.

## 3. Author or extend a local stack

A local stack is an ordinary stack file that happens to live in this repo and is reached by
`./path`. It never needs publishing.

```yaml
# .agentic-toolkit/catalog/stacks/team.yaml
description: Team conventions layered over the shared default stack.
extends:
  - github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/default.yaml@main
root: ./definitions          # where bare names resolve; default is `.agentic-toolkit/catalog`
skills:
  - settle-decisions         # bare → <root>/skills/settle-decisions/SKILL.md in this repo
  - ./local-skills/foo       # path → relative to this stack file's directory
instructions:
  - house-style
```

Three constraints, all of them consequences of a stack being its own type:

- `root:`, `context:`, `memory:`, `bump:` and `platforms:` **do not exist on a stack**. Setting `memory:`
  or `platforms:` at the top level of a stack is a parse error that names the field and points at
  the entry manifest. (A stack's `root:` above is a *different* field with a different meaning:
  where bare names resolve, defaulting to `.agentic-toolkit/catalog`. The entry manifest's `root:`
  names the convention-scan root and defaults to `.agentic-toolkit/definitions`.)
- Bare names are valid only in a stack's per-category lists — never in `extends:` or `stacks:`,
  where every entry is a URL (long or `repo.git#name` form) or a `./path`.
- A bare name resolves inside the stack file's *own* source, so a bare name in a stack you
  fetched from another repo means a definition in that repo, not in yours.
- A bare name, and the name half of a `requires:` entry, cannot contain `#` or end in `.git`:
  those shapes are read as repository references, so `c#-helper`, `lang/c#.md` and `foo.git` are
  refused. List such a definition by `./path`, or rename it if something `requires:` it.

## 3a. Set the bump cooldown

`bump.cooldown_days` in `.agentic-toolkit/manifest.yaml` is the minimum age in days a tag must have before a
bump to it is accepted: default `7`, `0` disables it, a negative value is refused.

```yaml
bump:
  cooldown_days: 14
```

`bump.catalog` names a directory of the repo, relative to its root, that holds the catalog the bump
scan reads; an absolute path or one that climbs out with `..` is refused. The scan reads the stack
files under `.agentic-toolkit/catalog/stacks/`, or, when that directory does not exist, a root `stacks/`
holding a stack-shaped `.yaml` or `.yml` file: a map with a top-level `extends`, or whose every
top-level key is a Stack key and one is a category. A map with a `root` and a key that misses a
category by case or one trailing `s` (`skill:`) is read as a stack, so the check fails naming it. Any
other file there, and a stack-shaped one when `.agentic-toolkit/catalog/stacks/` exists (`shadowed by` it), is skipped and named in the report with the reason, and in the `--json` body's
`skipped` list as `{path, reason}`. Every scanned stack file must resolve its bare names under the same
root as `bump.catalog`; a mismatch fails `bump check` with a `RootMismatchError`.

Two limits. The age is the later of the commit's date and the annotated tag's date, and whoever made the commit or tag sets those dates, not the push, so any tag, annotated ones included, can pass the cooldown.
And the key is accepted from v0.27.0: parsing is strict, so a manifest carrying `bump:` is refused
by every binary released before that, and a manifest that sets `bump.catalog` is refused by every
binary released before that key existed. `bump:` is entry-manifest only; a stack that sets it fails
to parse.

## 3b. Suppress attribution

The default stack extends `no-attribution.yaml`, so a consumer on the default stack gets
it in cloud and local sessions alike. To adopt it without the default stack, list
`github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/no-attribution.yaml@main` under `stacks:`.
It lists the `no-attribution` setting, which renders
`attribution: {commit: "", pr: "", sessionUrl: false}` into `.claude/settings.json`. It is
Claude-only (`platforms: [claude]`). Limits: a higher-precedence settings scope that sets
`attribution` overrides it (whether a cloud platform does is not verified); a fresh cloud
checkout has no `.claude/` until something runs `agtk render`; comments and reviews posted
through the GitHub MCP tools get a "Generated by Claude Code" footer that no documented setting
removes (one issue report, claude-code issue 62791) and the Bash-only `no-authoring-footers`
hook cannot stop it; settings keys are copied verbatim, so a wrong `attribution` shape renders
and does nothing.

## 3b-2. Keep a session's output small

The default stack extends `lean.yaml`, so a consumer on the default stack gets all three of its
definitions. To adopt it without the default stack, list
`github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/lean.yaml@main` under `stacks:`.
The `write-less-code` and `proportionate-defenses` instructions render into `CLAUDE.md` (and
`AGENTS.md`); the
`output-style-concise` setting renders `outputStyle: Concise` into `.claude/settings.json`
(Claude-only, `platforms: [claude]`, Claude Code 2.1.237 or later). To keep your own style,
set `outputStyle` in a settings definition of your own or in `.claude/settings.local.json`,
which render never touches; render overwrites a value hand-written into `settings.json`. To drop
an instruction, shadow `write-less-code` or `proportionate-defenses` with one of your own. A shadowing
`proportionate-defenses` does not reach reviews, whose stack note includes the stack's own instruction:
add a repo review note of that name under `.agentic-toolkit/code-review/notes/` to replace it too. No
syntax excludes a single definition from a stack. Output styles do not reach subagents other than forks. The style files you
wrote are untouched, but the project selection in `settings.json` becomes `Concise` (a selection
in `settings.local.json` has higher precedence and stays), so a style selected in the project
file or in the user-level `~/.claude/settings.json` stops applying, along with any instructions
it carries. Codex
reads project guidance only up to a byte cap, so the instruction's ~1.8 KB can push nested
`AGENTS.md` files out of a session when the root file is already near it.

## 3c. Cloud session identity and signing

`agtk cloud init` gives a **Cloud session** your identity instead of the platform's, from three
environment variables: `AGTK_GH_USER` (git `user.name`), `AGTK_GH_EMAIL` (`user.email`) and
`AGTK_SIGNING_KEY_B64` (optional base64 OpenSSH private key, no passphrase, used to sign commits
and tags). Each identity variable applies on its own, globally and in each checkout with no
repo-local identity. With the key unset, no signing setting is touched and commits show as
Unverified. With none of the three set, the command changes nothing, prints one line and exits 0.

The default stack's `SessionStart` hook runs `agtk cloud init` every session and renders nothing; a session
with none of the three variables set is left alone (one line printed, nothing changed), and an
`agtk` that is missing is skipped silently. A failed run is reported in a `Note:` line, as is an `agtk` too old to have `cloud init`.
`agtk cloud init --render`, run by hand or from a setup script, runs `agtk render` (never `sync`) in each directory directly under `--render-root`
(default `/home/user`) that holds an entry manifest and a lockfile committed at `HEAD`; a render
refused over a hand-placed file at a render target is reported per checkout, and `agtk render
--force` is run by hand.

Environment recipe: set `AGTK_GH_USER`, `AGTK_GH_EMAIL` and `AGTK_SIGNING_KEY_B64` as environment
variables (the last from `base64 -w0 < key` on Linux, `base64 < key | tr -d '\n'` on macOS, of a
passphrase-less signing-only key registered on GitHub as a signing key); list only
the `default.yaml` stack; keep the setup script's install-agtk and `agtk render` lines, since a fresh
checkout has no gitignored `.claude/` for the hook to live in (the hook does not render), and drop its `git config --global`
and key-writing block. Whether the setup script re-runs per session is not verified. If it runs only when the environment is built, the hook runs only in a session on the checkout the script rendered whose gitignored `.claude/` is still there; a session on a fresh clone has no `.claude/`, so no hook and no identity, silently, until the setup script renders that checkout before Claude starts. In that case a session on an environment built before a lockfile change runs the output rendered at build time until `agtk render` is run in it or the environment is rebuilt; running `agtk render` after a lockfile bump is correct either way. The agent can read the signing key (the variable
and the 0600 file `~/.ssh/agtk_signing_key`), so the key should be signing-only and rotated; see
[ADR 0027](../../../docs/adr/0027-cloud-init-signs-with-the-users-own-key-when-one-is-supplied.md) and the fuller description in `docs/CONSUMER-GUIDE.md`.

## 3c-bis. Where to apply from, and agtk's own configuration

`--config <path>` (an entry manifest elsewhere: inside a `.agentic-toolkit/` directory it resolves
from that directory's parent and locks to `lock.yaml` beside it; anywhere else from its own
directory, locking to `<name>.lock.yaml` beside it) and `--source <dir> [--stack <name>]` (a toolkit
source tree) are mutually exclusive, are written **after** the subcommand, as in
`agtk sync --source ../toolkit --stack rust`, and are accepted only by the commands that resolve a
manifest; before the subcommand they are a usage error (exit 2). `agtk --version` is
`agtk version`.

`agtk render --with <path|URL[@ref]>` renders a stack over the repo's own stacks and content for
one run (repeatable; a later one beats an earlier one). A URL is `<repo>.git/<path>[@ref]` or
`<repo>.git#<name>[@ref]`, with no userinfo. `--stack` and `--source` replace the entry manifest's
stacks; `--with` adds to them, and is refused beside either and with `--scope user` (exit 2). It
beats the repo's stacks and local content; each collision it wins is reported on stderr, with the
executable content it adds (hooks, MCP servers, settings, definitions carrying `hooks:`). A
`--with` URL is always resolved live and its commit printed, even when the lockfile pins it; every
other ref reached through a `--with` stack is lock-first, live on a miss; refs the entry manifest
composes are never live. Live executable content is listed with its commit and confirmed with
`Proceed? [y/N]` before anything is written; `--yes` skips the question (usage error without
`--with`). Exit 1, nothing written: no terminal and no `--yes`, an answer other than `y`/`yes`, or
a network failure. `--dry-run` fetches and lists, never prompts. A local path's own executable
content is listed, not confirmed. Manifest and lockfile are not written: the next `agtk render`
without it, or a user-level session-start render at the next session start, prunes what it added on the platforms it renders,
and until then `agtk status` reports the drift and exits non-zero (it reads the Claude and Codex
sidecars, names a stack live in both once, and says when one is left on a platform taken out of
`platforms:`, which only putting the platform back and rendering removes). A local path resolves against the working
directory; its filesystem is rooted at the nearest ancestor holding `.agentic-toolkit/`, else the
file's own directory. Bare names and `root:` resolve under that root, `./` entries beside the stack
file, and a `../` leaving the root is refused.

agtk's own preferences are `${XDG_CONFIG_HOME:-~/.config}/agentic-toolkit/config.yaml` (`AGTK_HOME`
relocates agtk's directories), optional, with an unknown key an error. Keys: `auto_update.enabled`
(default `true`), `auto_update.check_interval` (default `24h`, at least `1h`), `usage.collector_port` (default `43180`) and `usage.outbox_max_bytes` (default 32 MiB; `0` holds nothing); each has an
`AGTK_<KEY>` environment override. The background check runs only for a release build, outside
`CI`, with a terminal on stderr, with `auto_update.enabled` true, `AGTK_NO_UPDATE_CHECK` unset and
at most once per interval. `agtk config show|path|edit|validate` shows each value with its origin,
prints the file's path, opens it in an editor and checks it. `agtk update --check` exits 10 when a
newer release exists, 0 when up to date and 1 for a dev build. Usage errors exit 2 everywhere but
`guard footers`; a command that fails with empty stdout did not start.

### The Collector

The opt-in `usage` stack
(`github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/usage.yaml@main` under
`stacks:`) renders two Claude Code hooks: at `SessionStart`, `agtk monitor start` then `agtk session
init CLAUDE`; at `UserPromptSubmit`, `agtk session prompt`. Both are silent, never fail a session
(the first can hold its start for up to 30 seconds) and set no environment variable, so a machine still needs `agtk usage login` and `agtk
monitor init`. Adoption on a developer machine, in GitHub Actions and in a cloud container, and what
leaves the machine, are in [`docs/USAGE-MONITORING.md`](https://github.com/pedromvgomes/agentic-toolkit/blob/main/docs/USAGE-MONITORING.md).

The Collector receives Claude Code's OTLP logs and forwards token-usage rows to the ingest endpoint
of the token `agtk usage login` stores. It listens, unauthenticated, on the loopback port
`usage.collector_port`. `usage.outbox_max_bytes` bounds its on-disk Outbox: a full Outbox drops its
oldest rows and counts them, and `0` holds nothing, so each export is forwarded before the reply,
except the held rows of a session waiting for its parent.
It forwards only sessions registered with it (`POST /v1/sessions`, sent by `agtk session init`,
`agtk code-review` and `agtk memory curate`); the events of any other session
are dropped and counted. A Collector started with a token of
another key id or endpoint forwards a running session only after that session is registered again;
rows are never sent under another token's destination. It
keeps only `api_request` events of registered sessions (the other sessions' events are dropped
and counted): request, session and prompt ids, model, the four token counts, timestamp, account,
email and organization ids, agent name and id, skill name and the harness version. Prompts, tool
inputs and parameters, file contents and the working directory are dropped while the record is
parsed, before anything is buffered or sent. Of `user_prompt`, `skill_activated`, `tool_decision`,
`tool_result` and `subagent_completed` events it reads only ids, times and the skill name, into
memory. It never sends the `parent_agent_id` it reads, which says which subagent started another, or the `duration_ms`, which
says when a request began.

A row's `prompt_id` is the prompt its work belongs to. A row keeps the `skill.name` of its request,
else takes the latest skill its agent had activated by then (named only with
`OTEL_LOG_TOOL_DETAILS=1`); the main agent's skills last for their prompt. Work belongs to whoever
started it: a subagent's rows take the prompt of the agent that started it, main agent or subagent,
as of the moment the subagent's first request began, and that agent's skill unless the subagent had
activated one. A finished subagent that is sent a new message runs again, and that run's rows take the
prompt and skill of what continued it; a `subagent_completed` event ends a run.
`POST /v1/prompts` (`session_id`, `prompt_id`) reports a prompt when it is submitted, before its first
request begins. A `tool_use_id` beside them says it is a **Wake-up**, whose rows then count to the prompt
and skill of the agent that started the work; a skill activated after the Wake-up is used before that
one. Without it the prompt keeps its own work. The first report of a prompt id is final, so work that
finishes while a prompt runs and is reported under its id changes nothing. A registration
with `parent_session_id` and `"await_parent": true` holds the
session's rows for ten seconds and stamps them with the parent's prompt and skill as of
`started_at` (RFC 3339), or of the registration when that is absent or in the future; `agtk` sends the
time its command started for the sessions it starts. Registering it again without `await_parent`, as its
own hook does, changes neither unless it names another parent. Limits (ADR 0070): an unreported Wake-up's work
is unattributed; when a typed prompt's report never arrived, background work that finishes while it runs
counts as its first report and takes its rows; a message typed while a Wake-up runs shares its prompt
id and counts to what started the Wake-up; a logs export interval above ten seconds leaves waiting sessions unattributed; a
killed Collector loses up to ten seconds of held rows, and a restarted one forgets prompts, skills
and stamps; a prompt or skill that arrives in the milliseconds between a subagent's launch and its first
request counts as what started it; without its `subagent_completed` event, a continued subagent's work
stays on the prompt and skill of the run before; a session started by a subagent is stamped as if the main agent
had started it at that time; of two skills asked for in one prompt, the second counts as nested in the first.

`agtk monitor init` turns on Claude Code's telemetry for every session started afterwards on the
machine. Run it after `agtk sync` and before Claude starts (`agtk sync && agtk monitor init`); a
running session keeps its old settings. It needs no ingest token and no Collector. It needs Claude
Code 2.1.217 or newer: with an older one, the logs, command text included, can go through a configured
proxy, and OTLP headers from Claude Code's managed settings can go to the Collector's port with them.
Every run reads `claude --version`, from the `claude` on `PATH`, whether or not a proxy is set, and for
an older version writes nothing and exits 1. When the version cannot be read it sets the variables,
exits 0 and says in its output that the version was not checked. A different, older version run later
is not covered. Under `env` in
`settings.json` of `CLAUDE_CONFIG_DIR`, else `~/.claude`, it sets `CLAUDE_CODE_ENABLE_TELEMETRY=1`,
`OTEL_LOGS_EXPORTER=otlp`, `OTEL_EXPORTER_OTLP_LOGS_PROTOCOL=http/json`,
`OTEL_EXPORTER_OTLP_LOGS_ENDPOINT=http://127.0.0.1:<usage.collector_port>/v1/logs`,
`OTEL_LOGS_EXPORT_INTERVAL=1000` and `OTEL_LOG_TOOL_DETAILS=1`, keeps every other setting and writes
nothing when they are already right. A new port needs it again. A user-scope render of a setting
with `env` removes these variables until it runs again. To turn telemetry off, delete the six
variables. It writes nothing and exits 1 when the file's `env` or its own environment sets
`OTEL_LOGS_EXPORTER`, the logs endpoint or the logs protocol while that source's logs endpoint is
not `http://127.0.0.1:<any port>/v1/logs`, naming the variable and never its value; an empty value
counts as unset. Managed settings are not read: they outrank these variables, and a logs destination
they set receives the tool details too. It also writes nothing and exits 1 when the file's `env` or
its environment sets `OTEL_EXPORTER_OTLP_HEADERS` or `OTEL_EXPORTER_OTLP_LOGS_HEADERS` to a
non-empty value, because the headers would be sent to the collector's port with the logs; removing
them lets it proceed. It does the same for a non-empty
`otelHeadersHelper` setting, a script whose output Claude Code adds as headers, read from the user
settings file only. It does the same when
`OTEL_LOG_TOOL_DETAILS`, the file's value or else the environment's, is set to something other than
`1`, `true`, `yes` or `on` (any case); removing it or setting it to `1` lets it proceed. When neither
sets it, it also writes nothing and exits 1 if `OTEL_TRACES_EXPORTER`, the file's value or else the
environment's, is non-empty and not `none` (any case), because tool inputs, such as command text,
would be added to those traces; setting `OTEL_LOG_TOOL_DETAILS` to `1` lets it proceed. It does
the same when `ENABLE_BETA_TRACING_DETAILED` is `1`, `true`, `yes` or `on` (any case) and
`BETA_TRACING_ENDPOINT` is non-empty, each the file's value or else the environment's, even with
`OTEL_TRACES_EXPORTER=none`, because tool inputs would be sent to that endpoint. Another
value of any of the six in the file that is not refused is replaced and named with the value it had,
as is an environment one the file overrides by setting a variable it did not have. That includes an
`http://127.0.0.1:<any port>/v1/logs` endpoint on another port, with its exporter and protocol, even
one of the user's own OpenTelemetry collector.
Once it succeeds, telemetry is also on for traces and metrics exported elsewhere: trace spans receive tool
inputs, the full text of Bash commands and any inline token included, and metrics only get real
agent, skill, plugin and MCP names in place of placeholders. While Claude Code's detailed beta
tracing is active (`ENABLE_BETA_TRACING_DETAILED` on and `BETA_TRACING_ENDPOINT` set), logs go to
that endpoint and the Collector gets none, also when the command succeeds because
`OTEL_LOG_TOOL_DETAILS` is already on. The output states this on every run. Metrics exporters are
not detected. Exit 0: set. 1: refused or failed. 2: usage error.

`agtk session init <source> [id]` sets `AGTK_SESSION_ID` and registers the session. `<source>` is
exactly `CLAUDE` (id from `session_id` of the session-start hook's stdin, written to
`CLAUDE_ENV_FILE`), `GHA` (id `GITHUB_RUN_ID`, written to `GITHUB_ENV`) or `SHELL` (new random id,
printed as an `export` line for `eval`). A given `id` wins; it is 1 to 200 of `A-Z a-z 0-9 . _ : -`.
`CLAUDE` and `GHA` print nothing on stdout. The monitoring environment is
`AGTK_MONITORING_ENVIRONMENT`, else `GHA` in GitHub Actions, else `CLAUDE_CLOUD` when
`CLAUDE_CODE_REMOTE` is `true`, else `LOCAL`. A `CLAUDE` session records an `AGTK_SESSION_ID` it
starts under as its parent, and a repeated registration without one keeps it. With no Collector
running nothing is sent or printed; a failed registration or unloadable `config.yaml` prints one
stderr line. Exit 0: variable set. 1: not set. 2: unknown source, invalid id or argument count.

Each Claude session that `agtk code-review` (`run`, `run --pr`, `loop run`) or `agtk memory curate`
starts gets its own id (`--session-id` and `AGTK_SESSION_ID`), is registered as a child and, once
registered, exports its logs to the Collector instead of any logs backend the shell names, which
receives none of that run's log events; the Collector keeps only the usage fields, and a run started
without `AGTK_SESSION_ID`, or with no Collector running, keeps the shell's logs settings. Its
metrics and traces are left as the shell has them when it already enables Claude Code telemetry, and
stay off otherwise. A registered run gets none of the OpenTelemetry headers the shell exports. A shell
that already enables that telemetry and sets `OTEL_EXPORTER_OTLP_HEADERS` needs them itself, so a run
started there is neither registered nor measured. A run is measured only with Claude Code 2.1.217 or later, since
older versions can send the logs through a proxy, or send the Collector headers set in managed settings:
an older one, or one whose version cannot be read, runs unregistered with the shell's own telemetry
settings, and nothing is printed. A run gets its own session only when
`agtk` itself has a non-blank `AGTK_SESSION_ID`, so a run from a plain terminal is not measured. The
child's monitoring environment is resolved as `agtk session init` resolves it. With no Collector, or
a registration that fails or exceeds five seconds, the run goes ahead and nothing is printed. Codex
runs are neither registered nor changed.

`agtk session prompt` is for a Claude Code `UserPromptSubmit` hook, which the `usage` stack renders. It sends
the Collector the session and prompt ids of every submitted prompt, with the tool use id for a Wake-up,
never the prompt's text, and sends nothing for input without both ids. It does not need
`AGTK_SESSION_ID`, prints nothing, waits at most one second and exits 0 whether or not anything was sent
(2 for a flag or argument it does not know).

`agtk monitor start` starts one detached Collector per machine or container. It needs an ingest
token (`agtk usage login`), replaces a Collector of a different agtk version or one sending with a different ingest token, and prints
`already running` when the running one is current, so a change to `usage.outbox_max_bytes` or
`usage.request_timeout` (read at start) takes effect after `agtk monitor stop` and a new start.
Only `HOME`, `PATH`, `TMPDIR`, `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `AGTK_HOME`, the proxy variables,
`SSL_CERT_FILE`, `SSL_CERT_DIR` and `AGTK_USAGE_*` reach the Collector from the starting shell;
`GH_TOKEN` does not.
`agtk monitor stop` waits for the exports being received to be answered, for held rows to be sent or
staged in the Outbox and for the process to exit;
rows held in the Outbox and not yet sent stay on disk; the next Collector whose ingest token has the same key id and endpoint sends them, and rows held for another token stay until such a Collector runs or the Outbox bound displaces them, so a container
or job discarded after stop sets `usage.outbox_max_bytes` to `0`. `agtk usage logout` does not stop a
running Collector, which keeps sending with the token it loaded until `agtk monitor stop`. The files `collector.pid`, `collector.log`, `collector.lock` and `monitor.lock` are in the usage state
directory, `${XDG_STATE_HOME:-~/.local/state}/agentic-toolkit/usage`.

When a session shows no data, run `agtk monitor status` first. It prints one fact a line (the
Collector and its port, version and Outbox bound, the token's key id, state and expiry, the Outbox,
sessions seen in the last 24 hours, the last forwards, and totals since the state directory was
created of dropped, lost, rejected and ignored; a large ignored number is normal), then the problems
and warnings with their next steps, and a one-line verdict. The last forwards shown are those of the
running Collector's ingest token, or of this shell's when no Collector runs; forwards recorded without
naming a token, as by an older Collector, are shown too. Problems: no Collector (`agtk monitor
start`); the port held by another program, or a listener that does not identify itself in time
(`usage.collector_port`); a Collector this usage state directory does not record, as when it was
started under another `XDG_STATE_HOME` (run it from the shell whose state directory started that
Collector, or set `usage.collector_port` to another port, then `agtk monitor start`; the sessions,
held rows, last forwards and totals here are not judged); no token here and no Collector, a malformed token, a token file readable by
others, not a regular file or one that cannot be opened, or a refused or revoked token (`agtk usage login`); an ingest service
that cannot be reached or a wrong endpoint; a Collector sending with another token (`agtk monitor
start`, with this token from the shell whose state directory started it when this one does not record it); and, in a shell with no token, a Collector whose last forward failed. A shell with no token is
otherwise healthy while a Collector runs, and the output says the token was not checked. Warnings: a
failed last forward while the token is accepted (rows held for this token are sent again once a forward succeeds, not those held for
another, and rows exported at bound 0 are not sent again; if it keeps failing while a Collector runs, `agtk monitor stop`, then `agtk monitor
start` from this shell, as the Collector keeps the proxy and CA settings of the shell that started it); rows held for another
ingest token than the Collector's, or than this shell's when no Collector runs (only a Collector whose
token has the same key id and endpoint sends them; otherwise they stay until the Outbox bound
displaces them, or at bound 0, which displaces nothing, until such a Collector runs); a Claude Code
session with no telemetry yet (`agtk monitor init`; normal before its first prompt); a session
registered under another token (resume it or run `/clear`); an expiring token; dropped or lost rows;
rows the ingest service rejected (not sent again; the reasons are in `rejected.log` in the usage state
directory);
events of unregistered sessions; an unreadable state file; a state file the Collector moved aside
(`*.corrupt-<n>`: rows in a moved Outbox batch are not sent, agtk never deletes the file, and the
warning stays until you do); a Collector of another version or Outbox
bound. It takes no lock, changes and creates nothing, sends the token only to the endpoint it names, as
an empty batch that stores nothing, within `usage.request_timeout`, and prints no token secret, email,
account id or working directory. Exit 0: collection works, warnings or not. 1: the status could not be
worked out (an unloadable `config.yaml` names its key). 2: usage error. 8: a problem, after the whole
report.

## 3d. Retire a label

`agtk backlog labels sync` creates and corrects the canonical `agtk:*` labels and deletes none. To
clear a **Retired label**, list them with `agtk backlog labels --retired`, then run `agtk backlog
labels sync --full` at a terminal: it prints a plan, asks for confirmation, moves every open issue
and pull request to the replacement label and deletes the retired one (ADR 0034). It refuses when
stdin is not a terminal, which stops every ordinary non-interactive run; the harness's permission
prompt is the backstop for a command wrapped to look interactive. A closed issue carrying the
retired label loses it, and a Factory that still applies the retired label by name fails afterwards.

## 3e. Keep ignored output fresh with a user-level hook

A repo on the default policy (rendered output gitignored, manifest and lockfile committed) has no
rendered output after a fresh clone until something runs `agtk render`. A `SessionStart` hook in
the **user-level** `~/.claude/settings.json` can run it on every session start, which keeps every
such repo current without per-repo setup. It has to be user-level: a per-repo hook lives in the
gitignored `.claude/` it would have to create.

Run `agtk render`, not `agtk sync`. `render` works from the committed lockfile and never touches
the network. `sync` relocks when the lockfile looks stale, so a hook wired to it resolves mutable
refs like `@main` live and writes whatever hooks and MCP servers they now point to into
`.claude/settings.json` and `.mcp.json`, with nobody having looked at what changed.

`render` still writes what the repo's own committed manifest, lockfile and `.agentic-toolkit/definitions/hooks/` and
`…/mcp/` name, verbatim, so a user-level hook fires in every repo it opens and does not make
an unreviewed repo safe. Trusting a repo's committed automation is the platform's workspace-trust
decision, not something this hook choice settles.

## 3f. Give the code review this repo's rules

A review's repo rules are **Review notes**: Markdown files directly in
`.agentic-toolkit/code-review/notes/` (a subdirectory is not read), applied in filename order and
independent of the review manifest. Optional front matter may set only `paths:` (globs; the note
applies only when the change since its origin base touches a matching, non-excluded file) and
`include:` (repo-relative file paths injected beneath the note; an absolute, `..`-escaping or
directory include is refused, a missing one is reported). Any other key is refused. Notes and
their includes are read at the origin base, or at the rules base of a stacked change, so a note
committed on the branch under review does not apply to that branch's own review. Nothing is read by default, and a review manifest that sets
`conventions:` is refused: name those documents in a note's `include:` instead.

On a stacked change the manifest, prompts, notes, includes, entry manifest, stacks and lockfile are
read at the **rules base**, on the branch the stack lands on, while the diff, `paths:` and a finding's
origin are still measured against the branch below. A pull request above the lowest of a GitHub stack
does this itself and fails when the landing branch cannot be read. A local review takes `--base
<branch below>` and `--rules-base <landing branch>` (`code-review run`, `explain`, `panels`,
`loop run --local`). A pull request in no stack, or the lowest of one, has no rules base.

A stack may also carry notes, in a `review-notes:` list (category `review-note`, file
`.agentic-toolkit/catalog/review-notes/<name>.md`; its `include:` is `instructions/<name>` or
`rules/<name>` of the same stack; no adapter renders it). A review resolves the entry manifest's
stacks at the origin base, or the rules base (below, "the base" is that commit): local stacks and
the lockfile from git, remote stacks at the base
lockfile's pins (the machine's lockfile when the base commits none) from the source cache only,
never fetched, so a cold cache or missing pin fails the review. A base lockfile that does not
parse or lacks a pin is repaired at the base itself (the review never reads the branch's lockfile).
The review skills, `panel-code-review` and `review-pull-request`, cache the base's pins before they
review, running `agtk fetch` in a temporary worktree of the base, so only the lockfile the
base commits is read; a person running `agtk code-review` directly caches them with `agtk fetch` on
a checkout of the base, since syncing the branch caches the branch's pins instead. Stack
notes come first, in name order; a repo note of the same file stem replaces one, and a
later-listed stack wins a collision. A review note under the repo's own definitions is refused;
put it in `.agentic-toolkit/code-review/notes/`.

A note may also point at a Markdown document of the repo by its path instead of including it: the
review writes the base's Markdown files, instruction files left out, to a directory the prompt
names; on a pull request they are those at the tip of the branch it lands on. The default stack does so for `docs/THREAT_MODEL.md`, `docs/ARCHITECTURE.md` and `DESIGN.md`,
with the notes `threat-model`, `architecture` and `design`. A repo that wants its own trust, module or
design rules followed adds the document, with `write-threat-model`, `write-architecture` or
`write-design`; one it lacks changes nothing. Fuller reference:
`docs/CONSUMER-GUIDE.md`, "Review notes".

## 3g. Answer the review loop's questions

A pull request labelled `agtk:needs-human` waits for its owner: `agtk code-review ask --pr N` posted an
**Owner question** thread per decision. `agtk pr wait` exits 9 when
nothing else needs action and a question waits, which it does until its answer is applied. The pull request opens whatever the review before it ended as, so
such a thread can concern a finding carried from there.

The owner replies on the thread, from an account that can push, with a line it offers: `agtk: defer` (to
an issue), `agtk: direct <how>` (one attempt), `agtk: more` (try the refused step again),
`agtk: cleared` (the text is harmless) or `agtk: stop`. Never answer for them. `agtk code-review answers
--pr N --apply`, on the pull request's head branch, applies the answers and removes the label once
no question waits; without `--apply` it only reports, and with no ledger it refuses. The label is only a
signal: taking it off by hand changes nothing.

The loop's ledger is on the branch `agtk-state` of `origin`, so any clone goes on with the loop. agtk
pushes to that branch with the user's own git credential; never edit, protect or delete it. Everybody who
can read the repository can read it, and `agtk code-review approve` never does.

After `defer` or `cleared` the owner resolves the finding's thread and the question's, and
`agtk code-review approve --pr N` passes over that finding; the head still needs a complete review,
submitted after the base branch was last changed or force-pushed (`agtk code-review run --pr N --force` posts one).
Without an answer the finding keeps blocking, even with its thread resolved. Fuller reference:
`docs/FEATURE-FLOW.md`, "When the loop asks you".

## 3h. Rate a pull request's risk

`agtk pr assess owner/repo#N` prints `{version, repo, number, head, base, level, reasons,
referral_pending, model_level, model_reasons, model_error}`; `level` is `low`, `medium` or `high`, the
higher of what the facts force and what a model rates. Nothing is written to GitHub.
It exits 0 with a rating whatever the level, 1 when it cannot determine one, and 2 for a flag or
argument-count error. Run it in a checkout whose `origin` is `owner/repo`, with a token that also has
`actions: read`. Run inside a CI job of the same pull request, its own check is still running, so it
rates `high`.

The model is Claude Sonnet through the `claude` CLI unless `merge.assessment` (`provider`, `model`,
`prompt`, a file under `.agentic-toolkit/`) says otherwise. `codex` is refused as `provider`, as a failed
run: it takes no per-tool grant, so its run could read any file the user can. The model runs even when the facts force `high`. A
run that fails, is blocked or gives no usable answer exits 1, except where the facts force `high`: the
rating is then printed with the failure in `model_error`. A diff over 256 KiB is not cut and rates `high`.
A binary file, one whose diff is not valid UTF-8 or holds a NUL byte, is named in the diff without its
contents, and each such file rates `high` under `hidden_contents`, a real image or Latin-1 text included. So does an added, moved or removed
submodule, which is in the diff as its commit ids, without its code, and an added, changed or removed
Git LFS pointer, which is in the diff without the file it stands for.

The facts force `high` when a check is not green or there is none (`lydite/referral`
and skipped checks alone are none), a check of a `pull_request` workflow run created before the base
branch was last changed or force-pushed still counts (a re-run keeps that time: close and reopen the
pull request, or push a commit), a thread is unresolved, the review App
has not approved the head since the base branch was last changed or force-pushed, a dangerous path changed, a changed
file's contents are left out of the model's diff, or there is no `merge:` block. A thread wholly by
lydite's bot (`--lydite-app`) is left out.

A stacked pull request's changed files include those of the unmerged pull requests below it. Approval,
checks and threads are only the named pull request's, so rate each lower one on its own.

```yaml
merge:                         # .agentic-toolkit/manifest.yaml
  ceiling: low                 # required: low or medium
  review_app: my-review-app    # required
  dangerous_paths:             # globs; a plain path covers all below it
    - deploy/**
    - .agentic-toolkit/code-review
    - .agentic-toolkit/lock.yaml
```

The last two are not among the paths dangerous in every repository (`.github/workflows/**`,
`.github/actions/**`, `.lydite/**`, `.agentic-toolkit/manifest.yaml` and the `assessment.prompt` file).
The first decides how later pull requests are reviewed, and the second pins the stacks whose hooks and MCP
servers are rendered, so list both in a repository that merges on the rating.

The block is read from the tip of the branch the change lands on, never from the pull request. An older
`agtk` rejects a manifest carrying `merge:`, so add it only once a release carries it, and the same for
later keys inside it. A glob whose last segment has no `*` or `?` also covers everything below that path. `**` must be a whole path segment (`dir/**/*.sh`). A glob that uses `**` any other way,
or has brackets, braces, a backslash or a leading `!`, rates every pull request `high`. Fuller reference: `docs/CONSUMER-GUIDE.md`, "Rating a pull request's risk".

## 4. Gotchas

**Your own scanned content wins every collision.** The entry manifest's `stacks:` are walked
first, its convention root is scanned after, and the winner for a `(category, name)` is whatever
merged last. Locally-scanned content therefore overrides anything a stack contributed, without
any rule specific to it — it is the ordinary last-wins overlay plus the visit order. An override
is reported as a diagnostic, not an error.

**A file-shaped override collides on the frontmatter `name:`, not on the entry you wrote.** For
rule, instruction, command, hook, mcp and setting, the name comes from the file's own
frontmatter (falling back to the filename). So a local `.agentic-toolkit/definitions/instructions/style.md` intended
to replace an upstream instruction whose frontmatter says `name: house-style` does not replace
it — the two have different names and both render. Match the upstream `name:` to override it.
Skills and agents are not affected: their name is the bundle directory's name, and frontmatter
must agree with it — except a skill imported by URL, which renders under the name it declares.

**Source URLs are matched byte-for-byte.** The lockfile is keyed on the exact `(URL, ref)`
strings, with no canonicalization — adding or dropping a `https://` prefix, a trailing slash or
a `www.` is a different source, so re-spelling a locked URL always means another `agtk lock`.

**An empty `ref:`, or `@HEAD`, is answered by the URL's only pin, or by the one marked `default: true`.**
`agtk lock` writes the mark, on the default branch's row, when a URL has more than one. A
lockfile with several unmarked rows for a URL referenced without a ref is refused with
`the repository is pinned at several refs`: run `agtk lock`. `agtk` older than the mark refuses
a lockfile that carries it.

**A ref is a branch, a tag or a full commit SHA.** A name is matched whole, as `git fetch` does:
a tag wins over a branch of the same name. An abbreviated SHA is not a ref.

**A pin outlives its ref.** When a locked ref has moved, or the remote says it has no such ref,
the pinned commit is fetched by SHA, or else found in history, and the verified commit is always
the pin. `agtk lock` then fails for a manifest that still names the gone ref, and
`agtk bump check` reports its pin as an error. Any other fetch failure, such as an unreachable
host, is reported at once.

**An agent's `model:` is not written for `codex`**, since it names Claude's models: the subagent
inherits the session's model and the render says so. `extensions.codex.model` pins a Codex one.
An agent's `extensions.codex.mcp_servers` names `mcp` definitions (one with no
server rendered for Codex is left out and reported), and `skills_config` is a list, written as
`[[skills.config]]`.
On `codex` an agent's `tools:` restricts nothing and the files beside its `AGENT.md` are not written
(the render reports both, the first only without `extensions.codex.sandbox_mode`). A skill with
`disable_model_invocation` and a converted command get an `agents/openai.yaml` that hides them from the model.

**Codex expands no `${VAR}` in an MCP server.** The adapter translates an `env` entry
`NAME: ${NAME}`, a header that is exactly `${VAR}` and `Authorization: Bearer ${VAR}`. A server
with a reference anywhere else is left out and named by the render; give it a form Codex takes with
`extensions.codex` `args`, `url`, `env_vars` (replaces the `env` entries it names) or
`bearer_token_env_var` (replaces `Authorization`). Context7 reads `CONTEXT7_KEY` on Claude and
`CONTEXT7_API_KEY` on Codex.
`extensions.codex.bearer_token_env_var` is written for a streamable http server only; on stdio the
render leaves it out and says so.

**On the `codex` platform only, a skill and a command sharing a name collide.** Both resolve to
`.agents/skills/<name>/SKILL.md`; the skill wins and the command is dropped from the Codex
render, reported on stdout rather than raised as an error. Claude Code keeps `.claude/skills/`
and `.claude/commands/` apart, so the same pair renders fine there — which is why the collision
is a skip and not a failure.

**`.agtk-manifest.json` is what makes a render safe to re-run.** The sidecar records every
whole-owned file a render wrote (skills, agents, commands, rules) with its content hash. A file
in it is overwritten freely; a file present on disk but *absent* from it makes the render refuse
with `exists and is not tracked by agtk; rerun with --force to overwrite`. Deleting the manifest
does not reset anything — it escalates every previously-rendered file to untracked, so the next
render refuses on all of them. A directory where a render writes a file is replaced when it holds
nothing but files the sidecar records, or no file; otherwise the render refuses, `--force` or not,
until you move your files out of it. A file of yours where a render needs a directory is refused
the same way.

The sidecar also lists the files rendered executable. A render rewrites a file when its content, or
the execute bit of its source, differs from that record; it does not read the mode on disk, so
`agtk status` does not notice a manual `chmod`. Status compares the recorded files of both
platforms (a Codex line opens with `codex:`), not the managed keys of `settings.json` or
`config.toml`. A rendered file is replaced, never written through:
a symbolic link at its name becomes a regular file (an untracked one needs `--force`).

Every path a project render reads, writes or removes (rendered files, `settings.json`,
`.mcp.json`, `CLAUDE.md`, `.codex/config.toml`, the sidecars and every file they record) has to
stay inside the project and out of any `.git` directory once its links are followed. Otherwise that
platform's render writes nothing and `agtk status` reports the refusal. Links that stay inside the project work, such as
`CLAUDE.md -> AGENTS.md`. For an existing link that leaves it, `.claude/skills` into a dotfiles
repository say, remove the link and render again. A sidecar entry that climbs out of its root with
`..` fails the same way until it is deleted. `--scope user` is exempt: it follows a
directory you link elsewhere, and still replaces a link at a rendered file's own name.

In a git repository, a local definition, context file, local stack or bundle companion is read only
when git tracks it, `--source` and `--with` trees each by their own repository: `git add` a new one
you wrote before rendering it, or the command fails with `git does not track <file>`. When it names a
file you did not write, do not stage it: a branch can point a render at a private file. A submodule's
files and those marked `skip-worktree` or `assume-unchanged` are refused too. The entry manifest, the
lockfile and the memory store are not covered.

The context file, local definitions and local stacks may be relative links to a regular file inside
the project and outside `.git`; an absolute link, one that leaves it and a linked scanned directory
fail the command, as do a dangling link and a skill, agent or command group that is a link to a
directory. A linked lockfile or manifest is read and written only when it leads inside the project
(for a lockfile under `--source`, the apply directory) and outside `.git`. A `--config` or `--with`
path elsewhere has to stay in the git repository it is written in.

**`CLAUDE.md` has a managed region.** `agtk` owns only what sits between
`<!-- BEGIN AGTK MANAGED -->` and `<!-- END AGTK MANAGED -->`; content outside the markers
survives verbatim, and a hand-edit inside them is overwritten by the next render with no warning.
A marker counts only alone on its line. A file with marker lines other than one BEGIN followed by
one END is refused and left as it is, and so is an instruction body with a marker line.
A `CLAUDE.md` with no markers gets the block appended; a missing one is created with just the
block. To change what is inside the region, change an instruction definition. Under the `codex`
platform `AGENTS.md` is `agtk`'s file outright, regenerated from `instructions:` plus an index of
`rules:` on every render. Under `--scope user` it is `~/.codex/AGENTS.md`, with absolute rule
links (`$CODEX_HOME` is not read).

**Before your first render, move existing MCP servers, hooks and permissions into definitions,
or the render replaces them.** In `.claude/settings.json`, `.mcp.json` and `.codex/config.toml`,
`agtk` owns each key it renders, as a whole: hand-written entries under it, from before the first
render or since, are dropped, with no refusal. A key an earlier render wrote stays `agtk`'s until
a render with nothing to put there removes it, hand-written entries included. Keys no render has
claimed are preserved. Codex keys are dotted paths (`features.hooks`, not only top-level ones).
This applies to `--scope user` too, where the home-directory files are usually not under version
control; Claude user scope writes no MCP servers.

**Only the namespace is read.** A repo's content defaults to `.agentic-toolkit/definitions/`
(its own definitions), `.agentic-toolkit/memory/` (the memory store) and `.agentic-toolkit/catalog/`
(what it publishes, with stacks in `catalog/stacks/`). `agentic/`, `.memory/`, a root
`definitions/` or `stacks/`, and a manifest or lockfile at the repository root are not read, and
agtk does not report them. Setting `root:`, `memory.root` or `bump.catalog` in the entry
manifest names a different location for that directory. Update agtk before bumping a pin that
moves a stack's content: an older agtk reads an empty memory store on the moved layout.
`docs/MIGRATION.md` has the commands.

**A stack can be gone from its source repository.** `agtk lock`, `agtk lock --frozen` and a
re-locking `agtk sync` then exit 1 with `failed to parse stack manifest`, and `agtk bump check`
reports the pin as `error` once a version it compares lacks the stack; a
manifest on `@main` meets this without changing. Take the stack's
line out of the manifest and run `agtk sync`, which also removes its hooks from
`.claude/settings.json`. Until then `agtk render`, and `agtk sync` with an unchanged manifest,
use the locked version.

**Rendered trees are not places to commit into.** `.claude/`, `.agents/` and `.codex/` belong to
their platform. Keep your own content — definitions under `root:`, the memory store — outside
them.
