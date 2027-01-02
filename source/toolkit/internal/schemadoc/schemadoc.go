// Package schemadoc renders the human-facing schema docs from the Go struct
// definitions in internal/definitions, internal/stack and internal/lockfile.
// The structs are the canonical schema; this package keeps the documentation in
// lockstep with them.
//
// Run through the generator at tools/schemagen:
//
//	make generate
//
// or directly, from the module directory:
//
//	go -C source/toolkit run ./tools/schemagen
//
// The module is source/toolkit, so a bare `go generate ./...` from the repo root
// finds no module at all.
//
// Output:
//   - docs/SCHEMA.md         — toolkit-side definitions schema
//   - docs/CONFIG-SCHEMA.md  — consumer-side stack + lockfile schema
//
// The entrypoint is a separate package holding nothing but func main, so that
// everything here is reachable from a test. A func main is not.
package schemadoc

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	defs "github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	lock "github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	rev "github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	stk "github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// categoryDoc carries the hand-written prose for a category alongside the
// struct sample we reflect over for the field tables.
type categoryDoc struct {
	Category    defs.Category
	Title       string
	PathPattern string
	FileShape   string // "Markdown + YAML frontmatter" or "YAML manifest"
	Intro       string
	Sample      defs.Definition
	Example     string
	Notes       string // optional trailing notes; rendered after the example
	// OwnFields documents only the struct's own fields, under a heading about the
	// document rather than Common's frontmatter. For a category whose file is a
	// foreign format that carries none of Common's keys.
	OwnFields bool
}

var categories = []categoryDoc{
	{
		Category:    defs.CategorySkill,
		Title:       "Skills",
		PathPattern: ".agentic-toolkit/catalog/skills/<name>/SKILL.md",
		FileShape:   "Markdown + YAML frontmatter",
		Intro:       "A skill is a reusable, self-contained piece of agent capability — a prose body that an adapter renders into the platform's native skill format. Skills live in their own subdirectory so they can ship bundled resources (templates, allowlists, scripts) alongside SKILL.md.",
		Sample:      &defs.Skill{},
		Example:     "---\nname: my-skill\ndescription: Short description shown in tooling.\n---\n\n# Skill body\n\nMarkdown content rendered into the platform skill format.\n",
	},
	{
		Category:    defs.CategoryRule,
		Title:       "Rules",
		PathPattern: ".agentic-toolkit/catalog/rules/<name>.md",
		FileShape:   "Markdown + YAML frontmatter",
		Intro:       "A rule is a guidance document that platforms attach to the agent's context — either always-on or scoped to matching files. Canonical scoping uses doublestar globs in the `paths` field; adapters translate to per-platform syntax.",
		Sample:      &defs.Rule{},
		Example:     "---\ndescription: Use 4-space indentation in TSX files.\npaths:\n  - \"**/*.tsx\"\n---\n\nWhen editing TSX, prefer 4-space indentation.\n",
	},
	{
		Category:    defs.CategoryInstruction,
		Title:       "Instructions",
		PathPattern: ".agentic-toolkit/catalog/instructions/<name>.md",
		FileShape:   "Markdown + YAML frontmatter",
		Intro:       "An instruction is prose concatenated into the platform's top-level instruction file (CLAUDE.md, AGENTS.md, copilot-instructions.md) inside an `agtk:start`/`agtk:end` managed region. Instructions carry no scoping or extensions — they are global by design.",
		Sample:      &defs.Instruction{},
		Example:     "---\ndescription: Standing instruction concatenated into AGENTS.md.\n---\n\nAlways commit with a Co-Authored-By trailer.\n",
	},
	{
		Category:    defs.CategoryAgent,
		Title:       "Agents (subagents)",
		PathPattern: ".agentic-toolkit/catalog/agents/<name>/AGENT.md",
		FileShape:   "Markdown + YAML frontmatter",
		Intro:       "An agent is a named subagent the parent agent can delegate to. Canonical fields cover the common ground across Claude/Cursor/OpenCode; platform-specific knobs (memory, isolation, sampling, etc.) sit under `extensions`. Agents live in their own subdirectory so they can ship companion files (prompts, tools, fixtures) alongside AGENT.md.",
		Sample:      &defs.Agent{},
		Example:     "---\ndescription: Code-review subagent.\nmodel: sonnet\ntools: [Read, Grep, Glob]\ncolor: blue\nextensions:\n  claude:\n    permission_mode: plan\n---\n\nYou are a careful code reviewer.\n",
		Notes:       "**Tools** uses the Claude tool-name vocabulary (Read, Grep, Bash, Edit, Write, Agent, …). Adapters map to other platforms' tool names where possible and warn-and-skip on unmapped names.",
	},
	{
		Category:    defs.CategoryCommand,
		Title:       "Commands (slash commands)",
		PathPattern: ".agentic-toolkit/catalog/commands/<name>.md  (nesting allowed: .agentic-toolkit/catalog/commands/<group>/<name>.md)",
		FileShape:   "Markdown + YAML frontmatter",
		Intro:       "A command is a reusable prompt template invoked via slash syntax. Nested directories produce namespaced names: `commands/git/commit.md` is referenced as `commands/git/commit` in cross-references and translated to `/git:commit` (Claude) or `/git/commit` (OpenCode).",
		Sample:      &defs.Command{},
		Example:     "---\ndescription: Run the project linter.\nargument_hint: \"[paths...]\"\ntools: [Bash]\n---\n\nRun lint on $ARGUMENTS.\n",
		Notes:       "**Body interpolation portability:**\n\n- `$ARGUMENTS` — portable across Claude and OpenCode; Cursor appends free text after the command name.\n- `$1`, `$2` (positional) — OpenCode-only.\n- `` !`cmd` `` (shell) and `@filename` (file injection) — OpenCode-only.\n\nThe parser does not validate body content — these are notes for portable authoring.\n\n**Cursor caveat:** Cursor commands carry no frontmatter at all. The Cursor adapter strips frontmatter and writes the body verbatim, dropping `description`, `tools`, `model`, and `argument_hint` with a doctor-time warning.",
	},
	{
		Category:    defs.CategoryHook,
		Title:       "Hooks",
		PathPattern: ".agentic-toolkit/catalog/hooks/<name>.yaml",
		FileShape:   "YAML manifest (no body)",
		Intro:       "A hook attaches a handler to a lifecycle event. Canonical handler types are `command` (shell) and `prompt` (LLM call) — the universal pair across declarative-hook platforms. Claude-specific handler kinds (http, mcp_tool, agent) live under `extensions.claude`.",
		Sample:      &defs.Hook{},
		Example:     "name: log-tools\ndescription: Log every tool invocation.\nevent: PreToolUse\nmatcher: \"Bash|Edit|Write\"\nhandler:\n  type: command\n  command: \"echo $TOOL >> /tmp/agtk-tools.log\"\nfail_closed: false\ntimeout: 5\n",
		Notes:       "**Event vocabulary.** The parser does not validate event names; adapters do at render time and skip-with-warn for events they don't support. Three rough sets:\n\n- **Portable** (Claude ∩ Cursor, normalized to Claude's CamelCase): `SessionStart`, `SessionEnd`, `PreToolUse`, `PostToolUse`, `PostToolUseFailure`, `SubagentStart`, `SubagentStop`, `Stop`, `PreCompact`, `UserPromptSubmit`.\n- **Claude-only** (examples): `PostToolBatch`, `Notification`, `TaskCreated`, `PostCompact`, `PermissionRequest`, `PermissionDenied`, `StopFailure`, `InstructionsLoaded`, `ConfigChange`, `FileChanged`, `WorktreeCreate`, `WorktreeRemove`.\n- **Cursor-only** (examples): `beforeShellExecution`, `afterShellExecution`, `beforeReadFile`, `afterFileEdit`, `afterAgentResponse`, `afterAgentThought`.\n\n**OpenCode** does not support declarative hooks; OpenCode adapter generates a TS plugin shim from each hook definition (future slice).",
	},
	{
		Category:    defs.CategoryMCP,
		Title:       "MCP servers",
		PathPattern: ".agentic-toolkit/catalog/mcp/<name>.yaml",
		FileShape:   "YAML manifest (no body)",
		Intro:       "An MCP server definition declares one Model Context Protocol server. Canonical transports are `stdio`, `http`, and `sse`; transport-specific fields are mutually exclusive (parser-enforced). Adapters merge the selected MCP definitions into each platform's native config (`.mcp.json`, `.cursor/mcp.json`, `.vscode/mcp.json`, `opencode.json`).",
		Sample:      &defs.MCPServer{},
		Example:     "name: filesystem\ndescription: Filesystem MCP server.\ntransport: stdio\ncommand: \"${HOME}/bin/mcp-fs\"\nargs: [\"--root\", \"${WORKDIR:-/tmp}\"]\nenv:\n  LOG_LEVEL: info\n",
		Notes:       "**Server scope** (local/project/user) is decided by the consumer at sync time via `.agentic-toolkit/manifest.yaml`, not by the definition. A single MCP definition can be installed at any scope.\n\n**Variable expansion.** Field values may use `${VAR}` and `${VAR:-default}` (canonical, matches Claude). Claude's `.mcp.json` carries them as written and Claude Code expands them. Codex expands none, so the codex adapter translates three forms to the key Codex reads the variable through:\n\n- an `env` entry `NAME: ${NAME}` (the same name) to `env_vars`\n- a header that is exactly `${VAR}` to `env_http_headers`\n- an `Authorization` header that is exactly `Bearer ${VAR}` to `bearer_token_env_var`\n\nA server with a reference in any other `command`, `args`, `env`, `url` or `headers` value, the default form `${VAR:-x}` included, is not written to `.codex/config.toml`, and the render names the server and the field. `extensions.codex` `args`, `url`, `env_vars` and `bearer_token_env_var` give such a server a form Codex takes, each replacing the canonical value it stands for. Codex passes a stdio server only a few variables of its own environment, so name in `env_vars` each one the server reads.",
	},
	{
		Category:    defs.CategorySetting,
		Title:       "Settings",
		PathPattern: ".agentic-toolkit/catalog/settings/<name>.yaml",
		FileShape:   "YAML manifest (no body)",
		Intro:       "A setting carries an arbitrary fragment that adapters merge into the platform's settings file (e.g. Claude Code's `settings.json`). The fragment is intentionally untyped: agtk does not validate the platform's settings vocabulary — adapters do, at render time. Top-level keys in `value` map 1:1 to top-level keys in the rendered settings file. Override semantics are last-stack-wins on the whole definition (not on individual `value` keys); adapters record the keys agtk renders in a `_meta.agtk.managed` marker. agtk owns each of those keys as a whole: a render replaces it, hand-written entries included. A key stays agtk's until a render with nothing to put there removes it. Keys no render has claimed are preserved.",
		Sample:      &defs.Setting{},
		Example:     "name: deny-dangerous-shell\ndescription: Block destructive shell commands.\nvalue:\n  permissions:\n    deny:\n      - \"Bash(rm -rf:*)\"\n      - \"Bash(sudo rm:*)\"\n  env:\n    AGTK_DEBUG: \"1\"\n",
		Notes:       "**Pass-through.** The `value` map is decoded as `map[string]any`; agtk performs no platform-specific validation. Adapters validate keys against the target platform's settings schema and skip-with-warn on unsupported keys.\n\n**Granularity.** A single Setting definition is the dedupe unit. To split ownership of multiple top-level keys across stacks, use one Setting definition per concern.",
	},
	{
		Category:    defs.CategoryWorkflow,
		Title:       "Workflows",
		PathPattern: ".agentic-toolkit/catalog/workflows/<id>.yaml",
		FileShape:   "YAML document in hatua's format (no body)",
		Intro:       "A workflow definition is a document in hatua's workflow format. Its `id` is its name and must equal the file name under `workflows/`; hatua validates the rest of the document, so agtk's own struct names only `id` and `name`. A workflow definition renders nothing on any platform (ADR 0031): no adapter writes a file for it. Its source is read through `agtk workflow show <id> --json`, and the shape of that output through `agtk workflow schema`.",
		Sample:      &defs.Workflow{},
		OwnFields:   true,
		Example:     "id: triage-issue\nname: Triage an issue\nversion: 1\nstatus: published\ntriggers:\n  - id: opened\n    use: component.webhook\nsteps:\n  - id: label\n    use: component.script\n    with:\n      run: echo triage {{triggers.opened.inputs.issue}}\n  - id: summarise\n    use: component.agentic\n    with:\n      provider: claude-code\n      prompt: \"Summarise the labels: {{steps.label.stdout}}\"\n      worktree: inherit\n      agtk: none\n",
		Notes:       "**Resolution.** Layering, dedupe and lockfile pins work as for every other category: the last stack to list an `id` wins the whole definition.\n\n**Rendering.** None. A resolved set holding workflow definitions renders the same tree, dry run and drift report as one without them.",
	},
	{
		Category:    defs.CategoryReviewNote,
		Title:       "Review notes",
		PathPattern: ".agentic-toolkit/catalog/review-notes/<name>.md",
		FileShape:   "Markdown + optional YAML frontmatter",
		Intro:       "A review note is a rule a stack holds every repo that composes it to in a code review (ADR 0050). It is valid only in a stack's `review-notes:` list. Its front matter is a repo note's — `paths:` and `include:`, decoded strictly, and none of the Common fields — so its name is its file's stem. A review note renders nothing on any platform: no adapter writes a file for it.",
		Sample:      &defs.ReviewNote{},
		OwnFields:   true,
		Example:     "---\npaths:\n  - \"**/*.go\"\ninclude:\n  - instructions/comments\n---\n\nA comment states the rule as the code is now.\n",
		Notes:       "**Includes.** Each `include:` entry is `instructions/<name>` or `rules/<name>`, resolved among the definitions the stack that lists the note lists itself, and injected beneath the note without its front matter. The repo's own definitions are never consulted. Any other form, or a definition that stack does not list, is an error naming the note and the include.\n\n**Stacks only.** A review note under the entry manifest's own `root:` is refused at render: those files are read from the working tree, which a branch controls. A repo's own notes belong in `.agentic-toolkit/code-review/notes/`.\n\n**Resolution.** The last stack to list a name wins, as for every other category; a repo note of the same name replaces a stack note in a review.",
	},
}

// docsDir is the directory the generated schema documents are written to.
const docsDir = "docs"

// Generate writes both schema documents into the docs directory of the repo
// the working directory sits in.
func Generate() error {
	root, err := repoRoot()
	if err != nil {
		return err
	}
	for _, doc := range []struct {
		path string
		gen  func() ([]byte, error)
	}{
		{filepath.Join(root, docsDir, "SCHEMA.md"), render},
		{filepath.Join(root, docsDir, "CONFIG-SCHEMA.md"), renderConfig},
	} {
		out, err := doc.gen()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(doc.path), 0o755); err != nil { // #nosec G301 -- 0755: a docs directory in this repo, meant to be committed
			return err
		}
		if err := os.WriteFile(doc.path, out, 0o644); err != nil { // #nosec G306 -- 0644: generated schema docs in this repo, meant to be committed
			return err
		}
		fmt.Printf("schemagen: wrote %s (%d bytes)\n", doc.path, len(out))
	}
	return nil
}

// repoRoot walks up from the current working directory to the repo root.
//
// The landmark is .git, which is what "repo root" means — a directory in a
// clone and a file in a worktree, so neither is tested for. go.mod is the
// module's landmark, and the module sits under source/toolkit: keying on it
// would make where the generated docs land a consequence of where the module
// file sits, and moving the module file would silently relocate the
// documentation rather than fail. The catalog is not a landmark either, because
// source/toolkit/internal/definitions is a package of that name.
func repoRoot() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := cwd
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no .git found above %s", cwd)
		}
		dir = parent
	}
}

// render produces the full SCHEMA.md byte stream.
func render() ([]byte, error) {
	var b bytes.Buffer

	fmt.Fprintln(&b, "# agentic-toolkit definition schema")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "<!-- DO NOT EDIT — generated by source/toolkit/tools/schemagen from source/toolkit/internal/definitions struct definitions. Run `make generate` to refresh. -->")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "Every asset in `.agentic-toolkit/catalog/` parses into one of ten category structs. The struct definitions in `source/toolkit/internal/definitions/types.go` are the canonical schema; this document is regenerated from them.")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "## Layout overview")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "| Category | File path | Shape |")
	fmt.Fprintln(&b, "|----------|-----------|-------|")
	for _, c := range categories {
		fmt.Fprintf(&b, "| %s | `%s` | %s |\n", c.Category, c.PathPattern, c.FileShape)
	}
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "## Common fields")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "Every definition embeds the same `Common` base. Category is determined by the file's directory under `.agentic-toolkit/catalog/`; there is no `type:` field in YAML. `platforms` is an allowlist — omit it when the definition works on every platform; only set it to *narrow* (e.g. a Claude-only skill that depends on Claude features). When set, every populated `extensions.<platform>` block must reference a listed platform.")
	fmt.Fprintln(&b)
	commonDoc := docForType(reflect.TypeOf(defs.Common{}))
	writeFieldTable(&b, commonDoc.Fields)
	fmt.Fprintln(&b)

	for _, c := range categories {
		if err := renderCategory(&b, c); err != nil {
			return nil, err
		}
	}

	return b.Bytes(), nil
}

// renderConfig produces CONFIG-SCHEMA.md, the consumer-facing schema for
// .agentic-toolkit/manifest.yaml (the entry manifest), <catalog>/stacks/<name>.yaml
// (the shareable stack shape it composes), and .agentic-toolkit/lock.yaml.
func renderConfig() ([]byte, error) {
	var b bytes.Buffer

	fmt.Fprintln(&b, "# agentic-toolkit consumer schema")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "<!-- DO NOT EDIT — generated by source/toolkit/tools/schemagen from source/toolkit/internal/stack and source/toolkit/internal/lockfile struct definitions. Run `make generate` to refresh. -->")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "A consumer repo opts into the toolkit by committing two files in the `.agentic-toolkit/` directory at the repo root:")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "- `.agentic-toolkit/manifest.yaml` — the **entry manifest**: composes shared stacks and finds the rest by convention. Hand-edited.")
	fmt.Fprintln(&b, "- `.agentic-toolkit/lock.yaml` — pinned record of what the resolver actually fetched. Resolver-written; commit it.")
	fmt.Fprintln(&b)
	fmt.Fprintf(&b, "A repo that wants its own code review declares one more, optional file: `%s/%s`.\n", rev.ManifestDir, rev.ManifestFile)
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "## Stack manifest")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "**Path:** any `.agentic-toolkit/catalog/stacks/<name>.yaml` file in a repo published for sharing.")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "A stack layers other stacks (`extends:`) and lists its own definitions by name per category. It is a different, related shape from the entry manifest below — see ADR 0016.")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "### Fields")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(stk.Stack{})).Fields)
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "## Entry manifest")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "**Path:** `.agentic-toolkit/manifest.yaml`, or another file named by `--config`/`--stack`. Every path it names is relative to the repo root, the directory holding `.agentic-toolkit/`; a manifest `--config` names outside any `.agentic-toolkit/` directory resolves its paths from its own directory.")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "The entry manifest is its own type, not a Stack (see ADR 0016). Its category fields mean \"scan `root/<category>/` by convention\"; `root:`, `context:`, `memory:`, `platforms:` and `merge:` are native to the entry manifest alone and do not exist on a Stack reached through `extends:` or `stacks:`. Composing shared content into an entry manifest uses `stacks:`, distinct from a Stack's own `extends:`.")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "### Fields")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(stk.EntryManifest{})).Fields)
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### `memory`")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "Settings for the repo-resident memory store (`agtk memory ...`): where the store lives and which agent manages it.")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(stk.MemoryConfig{})).Fields)
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### `merge`")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "The repository's limit on merging pull requests (ADR 0080). An unknown key inside the block is a parse error, and a stack cannot carry it.")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(stk.MergeConfig{})).Fields)
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "`assessment` takes:")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(stk.MergeAssessment{})).Fields)
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### Per-entry resolution")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "Each entry in `extends:` and in the per-category lists (`skills`, `agents`, `rules`, `instructions`, `commands`, `hooks`, `mcp`, `settings`, `workflows`, `review-notes`) is a string that the parser disambiguates by shape:")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "- **External URL** — contains `.git/` as the boundary between repo URL and in-repo path. Optional `@<ref>` selects a git ref (branch, tag, sha). Example: `github.com/owner/repo.git/skills/foo@main`. The resolver fetches the repo and locates the bundle/file at the in-repo path.")
	fmt.Fprintln(&b, "- **Catalog reference** — `owner/repo.git#<name>[@<ref>]`, a short form of an external URL into another repository's published catalog. `#` expands to `<repo>.git/.agentic-toolkit/catalog/<category dir>/<name>`, the category directory coming from the list the entry sits in: `#default.yaml` in `extends:` or `stacks:` reads `stacks/default.yaml`, `#some-skill` in `skills:` reads `skills/some-skill`. The expansion is fixed and never read from the remote manifest. `@<ref>` stays last. The short and long forms of one definition share a single stack identifier and a single lockfile pin. Example: `github.com/owner/repo.git#default.yaml@main`. `#` is read as the catalog mark only in an entry that is neither a local path nor a long form with `.git/` before the `#`; those two take a `#` as part of the path. Anywhere else `#` is accepted only after a repo URL ending in `.git`; `repo.git` with nothing after it, `repo.git@v1` and `host/owner/repo#x` are refused.")
	fmt.Fprintln(&b, "- **Local path** — starts with `./` or `/`. Resolved relative to the directory holding the stack file itself. Example: `./team-skills/foo` in a stack at `repo/.agentic-toolkit/catalog/stacks/team.yaml` resolves to `repo/.agentic-toolkit/catalog/stacks/team-skills/foo`.")
	fmt.Fprintln(&b, "- **Bare name** — anything else. Resolved under `<root>/<plural>/<name>...` in the stack file's source FS. The default `root` is `.agentic-toolkit/catalog`; override it with the top-level `root:` field. A bare name, and the name half of a `requires:` entry, cannot contain `#` or end in `.git`: those shapes are read as repository references, so `c#-helper`, `lang/c#.md` and `foo.git` are refused rather than looked up under the root.")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "Bare names are not permitted in `extends:` — every extends entry must be either a URL (long or catalog-reference form) or a `./path`.")
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### Entry mapping form and actions")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "An entry in a per-category list may also be a mapping that carries actions to run against the directory the entry renders to. Only `skills` entries may carry actions, because only a skill renders to a directory. Block and flow YAML both work. The set of actions is closed: an unknown key, an unknown field or a missing `from`/`to` is a parse error.")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(stk.EntryMapping{})).Fields)
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "Each action is a mapping with exactly one key:")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(stk.Action{})).Fields)
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "`copy` takes:")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(stk.CopyAction{})).Fields)
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "```yaml")
	fmt.Fprintln(&b, "skills:")
	fmt.Fprintln(&b, "  - ref: github.com/owner/kit.git/skills/build@v1")
	fmt.Fprintln(&b, "    actions:")
	fmt.Fprintln(&b, "      - copy: { from: $SOURCE/shared, to: $TARGET/shared }")
	fmt.Fprintln(&b, "```")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "A skill imported by URL is parsed leniently: its modelled frontmatter fields are validated as for any skill, every other top-level key is kept as written and appears in the Claude render, and the Codex render drops each one and reports it. The imported skill's `requires:` is its own field and is never resolved as definition references. The skill's declared `name:` is the name it is keyed and rendered under, even when it differs from its directory.")
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### Override semantics")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "`extends:` is processed depth-first, post-order: each imported stack's entries apply before the importing stack's own entries, so the **importing** stack always wins on `(category, name)` collisions. Sibling extends apply in declared order, so later siblings override earlier ones. The entry-point file's own entries always win last.")
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### `Source` (URL extends entries)")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "Source identifies a fetchable git source. Currently only used internally by the resolver; consumers write URLs as plain strings inside per-category lists and `extends:`.")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(sourceref.Source{})).Fields)
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### Example")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "```yaml")
	fmt.Fprintln(&b, "extends:")
	fmt.Fprintln(&b, "  - github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/default.yaml@main")
	fmt.Fprintln(&b, "skills:")
	fmt.Fprintln(&b, "  - ./local-skills/internal-helper")
	fmt.Fprintln(&b, "  - github.com/some-team/their-skills.git/skills/lint-helper@v1")
	fmt.Fprintln(&b, "rules:")
	fmt.Fprintln(&b, "  - github.com/some-team/their-rules.git/rules/style.md@v1")
	fmt.Fprintln(&b, "```")
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "## Review manifest")
	fmt.Fprintln(&b)
	fmt.Fprintf(&b, "**Path:** `%s/%s` at the repo root.\n", rev.ManifestDir, rev.ManifestFile)
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "Declares the reviewers `agtk code-review` can staff a panel with, the panels themselves, and the rules that raise one panel to another. A repo with no manifest is reviewed by the one built into `agtk`; a repo with one is using it **whole**, because prompt bodies stay shareable through `builtin:` references rather than through a merge algorithm.")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "The location is fixed rather than configurable: the manifest is configuration, and `agtk` reads the whole directory at a git ref — the manifest together with the prompt bodies it names — so that a branch cannot rewrite the rules its own change is judged against.")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "### Fields")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(rev.Manifest{})).Fields)
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### `reviewers` entry, `judge`, `validator` (`Runner`)")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "One configured model invocation. It says which CLI, which model and which prompt, and nothing about what the run may do: every run in a review is read-only, and how that is enforced is a fact about the provider rather than something a manifest can weaken. A provider that cannot be confined to reading, or cannot bind its answer to a schema, is refused when the manifest is read rather than discovered by a failed run.")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(rev.Runner{})).Fields)
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### `panels` entry (`Panel`)")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(rev.Panel{})).Fields)
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### `defaults`")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "The panel each **context** starts from. A context is what a review runs against, and it decides what a run is obliged to do rather than what it may: a context that posts validates every panel that does not set `validate: false`.")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(rev.Defaults{})).Fields)
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### `escalate` entry (`Escalation`)")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "Rules only ever raise, so a mistaken rule costs money and never yields a shallower review than the default. Every rule is evaluated and the highest target wins, so the order they are written in carries no meaning. Depth is what a panel spends: its reviewers × quorum, with each `solo` reviewer counted once.")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(rev.Escalation{})).Fields)
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### Conditions")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "A condition is always `key: {operator: value}`. There is no bare form, because a bare form means a combinator is inferred — from how clauses nest, or from a neighbouring list — and two invisible combinators in adjacent lines is the defect this grammar exists to avoid. A list inside an operator means \"any of\", which the operator's own name forces; conjunction over a set is `all_in`, and conjunction over globs is two members of `all:`.")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "Operators are words. `>=` opens a YAML folded block scalar, so a rule written with one fails on the header option before any schema is consulted, and no error message produced afterwards can recover it.")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "| Key | Operators | Meaning |")
	fmt.Fprintln(&b, "|---|---|---|")
	for _, key := range rev.ConditionKeys {
		ops := make([]string, 0, len(key.Operators()))
		for _, op := range key.Operators() {
			ops = append(ops, "`"+string(op)+"`")
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", key, strings.Join(ops, ", "), key.Description())
	}
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "The `signals` vocabulary is closed and ships with the binary; `agtk code-review signals` lists it. Detecting a signal is language knowledge, which has to be tested somewhere other than a consumer's YAML — a repo that wrote its own patterns gets nothing the day it adds a second language. A repo's own escape hatch is `touches`, which is honest about being path-only.")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "| Signal | Fires on |")
	fmt.Fprintln(&b, "|---|---|")
	for _, sig := range rev.Signals {
		fmt.Fprintf(&b, "| `%s` | %s |\n", sig, sig.Description())
	}
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### Example")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "```yaml")
	b.Write(rev.DefaultManifestYAML())
	fmt.Fprintln(&b, "```")
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "## Lockfile")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "**Path:** `.agentic-toolkit/lock.yaml`, or `<name>.lock.yaml` beside a manifest `--config` names outside any `.agentic-toolkit/` directory")
	fmt.Fprintln(&b)
	fmt.Fprintf(&b, "The resolver writes the lockfile after a successful sync. It pins every source the run touched — every URL reached via the entry-point stack's `extends:` graph plus every URL reached via per-category URL entries. The current schema version is **%d**.\n", lock.Version)
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "### Top-level fields")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(lock.Lockfile{})).Fields)
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### `sources` entry (`ResolvedSource`)")
	fmt.Fprintln(&b)
	writeFieldTable(&b, docForType(reflect.TypeOf(lock.ResolvedSource{})).Fields)
	fmt.Fprintln(&b)

	fmt.Fprintln(&b, "### Example")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "```yaml")
	fmt.Fprintf(&b, "version: %d\n", lock.Version)
	fmt.Fprintln(&b, "sources:")
	fmt.Fprintln(&b, "  - url: github.com/pedromvgomes/agentic-toolkit")
	fmt.Fprintln(&b, "    ref: main")
	fmt.Fprintln(&b, "    sha: 0123456789abcdef0123456789abcdef01234567")
	fmt.Fprintln(&b, "  - url: github.com/anthropics/skills")
	fmt.Fprintln(&b, "    ref: main")
	fmt.Fprintln(&b, "    sha: fedcba9876543210fedcba9876543210fedcba98")
	fmt.Fprintln(&b, "```")
	fmt.Fprintln(&b)

	return b.Bytes(), nil
}

func renderCategory(b *bytes.Buffer, c categoryDoc) error {
	fmt.Fprintf(b, "## %s\n\n", c.Title)
	fmt.Fprintf(b, "**Path:** `%s`  \n", c.PathPattern)
	fmt.Fprintf(b, "**Shape:** %s\n\n", c.FileShape)
	fmt.Fprintf(b, "%s\n\n", c.Intro)

	t := reflect.TypeOf(c.Sample).Elem()
	doc := docForType(t)
	specific := filterOutCommon(doc.Fields)
	heading := "Frontmatter fields beyond Common"
	if c.OwnFields {
		specific = ownFields(t)
		heading = "Fields agtk reads from the document"
	}
	if len(specific) > 0 {
		fmt.Fprintf(b, "### %s\n", heading)
		fmt.Fprintln(b)
		writeFieldTable(b, specific)
		fmt.Fprintln(b)
	}

	subs := collectSubStructs(t)
	for _, s := range subs {
		fmt.Fprintf(b, "### %s\n\n", s.Title)
		writeFieldTable(b, s.Fields)
		fmt.Fprintln(b)
	}

	fmt.Fprintln(b, "### Example")
	fmt.Fprintln(b)
	fmt.Fprintln(b, "```yaml")
	fmt.Fprint(b, c.Example)
	if !strings.HasSuffix(c.Example, "\n") {
		fmt.Fprintln(b)
	}
	fmt.Fprintln(b, "```")
	fmt.Fprintln(b)

	if c.Notes != "" {
		fmt.Fprintln(b, "### Notes")
		fmt.Fprintln(b)
		fmt.Fprintln(b, c.Notes)
		fmt.Fprintln(b)
	}

	return nil
}

// fieldDoc captures one field's reflected metadata.
type fieldDoc struct {
	Name        string
	Type        string
	Required    bool
	Description string
}

// structDoc bundles a name + its fields. Used for both the top-level
// category struct (minus Common) and any nested sub-structs surfaced as
// separate sections (extensions, OAuthConfig, HookHandler, …).
type structDoc struct {
	Title  string
	Fields []fieldDoc
}

// fieldDocFor reflects one exported, non-embedded field. It reports false for
// a field the YAML document does not carry.
func fieldDocFor(f reflect.StructField) (fieldDoc, bool) {
	yamlTag := f.Tag.Get("yaml")
	if yamlTag == "-" {
		return fieldDoc{}, false
	}
	name, omitempty := parseYAMLTag(yamlTag, f.Name)
	if name == "" {
		return fieldDoc{}, false
	}
	desc := f.Tag.Get("agtkdoc")
	required, cleanDesc := parseAgtkdoc(desc)
	if !omitempty && desc == "" {
		required = true
	}
	return fieldDoc{Name: name, Type: renderType(f.Type), Required: required, Description: cleanDesc}, true
}

// docForType reflects t (must be a struct) and returns the field-level docs.
// Embedded structs are flattened into the parent's field list.
func docForType(t reflect.Type) structDoc {
	var fields []fieldDoc
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		if f.Anonymous && f.Type.Kind() == reflect.Struct {
			child := docForType(f.Type)
			fields = append(fields, child.Fields...)
			continue
		}
		if fd, ok := fieldDocFor(f); ok {
			fields = append(fields, fd)
		}
	}
	return structDoc{Fields: fields}
}

// collectSubStructs walks the category struct and returns each nested
// sub-struct (extensions blocks, OAuthConfig, HookHandler, …) for separate
// documentation.
func collectSubStructs(t reflect.Type) []structDoc {
	var out []structDoc
	seen := map[string]bool{}
	walkSubStructs(t, "", &out, seen)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out
}

func walkSubStructs(t reflect.Type, prefix string, out *[]structDoc, seen map[string]bool) {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		yamlTag := f.Tag.Get("yaml")
		if yamlTag == "-" {
			// not part of the YAML document, so not a documented nested type
			continue
		}
		if strings.HasPrefix(yamlTag, ",") || yamlTag == "" {
			// inline embedded → already covered
			if f.Anonymous {
				continue
			}
		}
		name, _ := parseYAMLTag(yamlTag, f.Name)
		if name == "" {
			continue
		}
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft.Kind() != reflect.Struct {
			continue
		}
		// Skip the Common base — already documented at the top.
		if ft.Name() == "Common" {
			continue
		}
		path := name
		if prefix != "" {
			path = prefix + "." + name
		}
		if seen[ft.String()] {
			continue
		}
		seen[ft.String()] = true
		fields := docForType(ft).Fields
		// Skip extension *wrapper* types — their fields are themselves
		// struct pointers, already rendered as their own sub-sections.
		if !isExtensionWrapper(ft) && len(fields) > 0 {
			*out = append(*out, structDoc{
				Title:  fmt.Sprintf("`%s` (%s)", path, ft.Name()),
				Fields: fields,
			})
		}
		walkSubStructs(ft, path, out, seen)
	}
}

// ownFields documents t's own fields, leaving out everything embedded, so a
// field that shares a name with one of Common's is still listed.
func ownFields(t reflect.Type) []fieldDoc {
	var out []fieldDoc
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.IsExported() && !f.Anonymous {
			if fd, ok := fieldDocFor(f); ok {
				out = append(out, fd)
			}
		}
	}
	return out
}

// filterOutCommon removes fields that came from the Common base from the
// per-category field list, since Common is documented separately.
func filterOutCommon(fields []fieldDoc) []fieldDoc {
	commonNames := map[string]bool{}
	for _, f := range docForType(reflect.TypeOf(defs.Common{})).Fields {
		commonNames[f.Name] = true
	}
	var out []fieldDoc
	for _, f := range fields {
		if commonNames[f.Name] {
			continue
		}
		out = append(out, f)
	}
	return out
}

func writeFieldTable(b *bytes.Buffer, fields []fieldDoc) {
	if len(fields) == 0 {
		fmt.Fprintln(b, "_(no fields beyond the Common base)_")
		return
	}
	fmt.Fprintln(b, "| Field | Type | Required | Description |")
	fmt.Fprintln(b, "|-------|------|----------|-------------|")
	for _, f := range fields {
		req := "no"
		if f.Required {
			req = "**yes**"
		}
		desc := strings.ReplaceAll(f.Description, "\n", " ")
		desc = strings.ReplaceAll(desc, "|", `\|`)
		fmt.Fprintf(b, "| `%s` | `%s` | %s | %s |\n", f.Name, f.Type, req, desc)
	}
}

// parseYAMLTag returns (name, omitempty). Returns an empty name when the
// field is excluded ("-") or inlined ("inline" without a name).
func parseYAMLTag(tag, fallback string) (string, bool) {
	if tag == "" {
		return fallback, false
	}
	parts := strings.Split(tag, ",")
	name := parts[0]
	omitempty := false
	for _, p := range parts[1:] {
		switch p {
		case "omitempty":
			omitempty = true
		case "inline":
			return "", false
		}
	}
	return name, omitempty
}

// parseAgtkdoc returns (required, description). The "required;" prefix
// marks a field as required regardless of yaml omitempty (for fields whose
// emptiness is meaningful but still required at the schema level).
func parseAgtkdoc(tag string) (bool, string) {
	if strings.HasPrefix(tag, "required;") {
		return true, strings.TrimSpace(strings.TrimPrefix(tag, "required;"))
	}
	return false, strings.TrimSpace(tag)
}

// isExtensionWrapper reports whether t is a per-category extension
// wrapper (e.g. SkillExtensions, AgentExtensions). The convention is the
// type name ending in "Extensions" and every exported field being a
// pointer-to-struct.
func isExtensionWrapper(t reflect.Type) bool {
	if !strings.HasSuffix(t.Name(), "Extensions") {
		return false
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		if f.Type.Kind() != reflect.Pointer || f.Type.Elem().Kind() != reflect.Struct {
			return false
		}
	}
	return true
}

func renderType(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Pointer:
		return renderType(t.Elem())
	case reflect.Slice:
		return "[]" + renderType(t.Elem())
	case reflect.Map:
		return "map[" + renderType(t.Key()) + "]" + renderType(t.Elem())
	}
	return t.Name()
}
