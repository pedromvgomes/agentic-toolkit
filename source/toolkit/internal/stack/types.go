// Package stack models a stack manifest — the shareable unit published at
// .agentic-toolkit/catalog/stacks/<name>.yaml in any repo — and
// EntryManifest, the distinct type a consumer's own
// .agentic-toolkit/manifest.yaml parses into (see entrymanifest.go and
// ADR 0016).
//
// A stack is a single YAML file with these fields:
//
//	description: optional, used by tooling when this stack is imported
//	root:        optional, default ".agentic-toolkit/catalog"; convention root for bare-name lookups
//	extends:     other stacks to layer under this one (URL or ./path)
//	skills:      []EntryRef
//	agents:      []EntryRef
//	rules:       []EntryRef
//	instructions:[]EntryRef
//	commands:    []EntryRef
//	hooks:       []EntryRef
//	mcp:         []EntryRef
//	settings:    []EntryRef
//	workflows:   []EntryRef
//	review-notes:[]EntryRef
//
// Override semantics: depth-first walk of `extends:`, post-order overlay
// (children apply before importer's own entries), entry-point file's
// entries win last. Same (category, name) pair = later wins.
//
// Per-entry shape (string in YAML, parsed into EntryRef):
//
//   - contains `.git/` → URL ref (external git source)
//   - starts with `./` or `/` → Path ref (local to this file's repo)
//   - otherwise → Bare name (resolved under <root>/<plural>/<name>...)
//
// A stack has no `platforms:`/`memory:` — those are EntryManifest-only
// fields, since rendering targets and the memory store's location are
// facts about the consumer repo, not about a shareable stack.
package stack

//go:generate go run ../../tools/schemagen

import (
	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
)

// DefaultRoot is the default value of `root:` when a stack file omits it:
// the repo's catalog, so a stack's bare names resolve among what the repo
// publishes. Used by the resolver to compute bare-name lookup paths.
const DefaultRoot = definitions.DefinitionsDir

// Stack is the deserialised stack manifest. It carries one EntryRef slice
// per definition category. The order in which entries appear in each
// slice is preserved; later entries within the same stack file win on
// (category, name) collisions.
type Stack struct {
	Description string       `yaml:"description,omitempty" agtkdoc:"One-line summary used by tooling when this stack is imported by another stack."`
	Root        string       `yaml:"root,omitempty"        agtkdoc:"Convention root for bare-name lookups, relative to the stack file's repo root. Defaults to \".agentic-toolkit/catalog\"."`
	Extends     []ExtendsRef `yaml:"extends,omitempty"     agtkdoc:"Other stacks to layer under this one. Applied in declared order; later entries override earlier ones. Each entry is an external URL (with .git/ boundary) or a local path (./...)."`

	Skills       []EntryRef `yaml:"skills,omitempty"`
	Agents       []EntryRef `yaml:"agents,omitempty"`
	Rules        []EntryRef `yaml:"rules,omitempty"`
	Instructions []EntryRef `yaml:"instructions,omitempty"`
	Commands     []EntryRef `yaml:"commands,omitempty"`
	Hooks        []EntryRef `yaml:"hooks,omitempty"`
	MCP          []EntryRef `yaml:"mcp,omitempty"`
	Settings     []EntryRef `yaml:"settings,omitempty"`
	Workflows    []EntryRef `yaml:"workflows,omitempty"`
	ReviewNotes  []EntryRef `yaml:"review-notes,omitempty" agtkdoc:"Review notes the stack carries for every repo that composes it. An entry manifest has no such list: a repo's own notes live in .agentic-toolkit/code-review/notes/."`
}

// MemoryConfig configures the memory store. It is deliberately not part of
// the overlay: a stack pulled in via `extends:` must not be able to decide
// where another repo commits its notes.
type MemoryConfig struct {
	// A struct tag cannot interpolate a constant, so the default is spelled
	// out here as well as in memory.DefaultRoot, and the two are held
	// together by a test rather than by the compiler.
	Root string `yaml:"root,omitempty" agtkdoc:"Store location, relative to the repo root (the directory holding .agentic-toolkit/). Defaults to \".agentic-toolkit/memory\"."`
	// Agent names the coding-agent CLI that curation drives. It is a
	// provider, not a definition of category `agent` and not the agent
	// running the session — see CONTEXT.md, which flags the collision.
	Agent string `yaml:"agent,omitempty" agtkdoc:"Coding-agent CLI that 'agtk memory curate' drives, e.g. \"claudecode\" or \"codex\". No default: curation is the one operation that spends money, so the repo names its provider or curation does not run."`
}

// EffectiveRoot returns Root if set, else DefaultRoot.
func (s *Stack) EffectiveRoot() string {
	if s.Root == "" {
		return DefaultRoot
	}
	return s.Root
}

// EntriesFor returns the EntryRef slice for cat. Returns nil for unknown
// categories rather than panicking — the parser already validates categories.
func (s *Stack) EntriesFor(cat definitions.Category) []EntryRef {
	switch cat {
	case definitions.CategorySkill:
		return s.Skills
	case definitions.CategoryAgent:
		return s.Agents
	case definitions.CategoryRule:
		return s.Rules
	case definitions.CategoryInstruction:
		return s.Instructions
	case definitions.CategoryCommand:
		return s.Commands
	case definitions.CategoryHook:
		return s.Hooks
	case definitions.CategoryMCP:
		return s.MCP
	case definitions.CategorySetting:
		return s.Settings
	case definitions.CategoryWorkflow:
		return s.Workflows
	case definitions.CategoryReviewNote:
		return s.ReviewNotes
	}
	return nil
}

// RefKind classifies the shape of one entry in a stack's per-category list
// or its `extends:` list.
type RefKind int

const (
	// RefBare names a definition by short name; the resolver looks it up
	// under <root>/<plural>/<name>... in the stack file's own repo.
	RefBare RefKind = iota
	// RefPath points at a local file or bundle directory in the stack
	// file's repo, ignoring `root:`. Always starts with "./" or "/".
	RefPath
	// RefURL points at an external git source, identified by the `.git/`
	// boundary in the URL. Carries an optional `@<ref>` git ref.
	RefURL
)

func (k RefKind) String() string {
	switch k {
	case RefBare:
		return "bare"
	case RefPath:
		return "path"
	case RefURL:
		return "url"
	}
	return "unknown"
}

// EntryRef is one parsed entry from a stack's per-category list. Parser
// only validates shape; loading/fetching is the resolver's responsibility.
type EntryRef struct {
	// Raw is the verbatim string from the YAML, kept for diagnostics.
	Raw string

	// Kind disambiguates the three resolution paths.
	Kind RefKind

	// Name is set for RefBare. For commands the value may contain '/'
	// separators (nested namespacing); for every other category Name is a
	// single segment.
	Name string

	// Path is set for RefPath, normalised (cleaned, leading ./ stripped
	// is *not* applied — keep authored form for diagnostics).
	Path string

	// URL is set for RefURL — the URL through and including any in-repo
	// path past the `.git/` boundary, i.e. the full external locator.
	URL string

	// Ref is set for RefURL when the user supplied `@<ref>`. Empty means
	// "default branch".
	Ref string

	// Actions are the copy actions the entry's mapping form declares, in
	// declared order. Empty for the plain string form.
	Actions []Action

	// shapeErr is a malformed mapping form, held until ParseBytes can
	// report it with the file path and a typed error kind.
	shapeErr *shapeError
}

// IsExternal reports whether this entry is an external URL ref.
func (e EntryRef) IsExternal() bool { return e.Kind == RefURL }

// ExtendsRef is one parsed entry from a stack's `extends:` list. It points
// at another stack manifest file, by URL or local path. Bare names are not
// permitted in `extends:` — the convention root is for definition lookups,
// not stack imports.
type ExtendsRef struct {
	// Raw is the verbatim string from the YAML.
	Raw string

	// Kind is RefURL or RefPath.
	Kind RefKind

	// Path is set for RefPath.
	Path string

	// URL is set for RefURL.
	URL string

	// Ref is set for RefURL when the user supplied `@<ref>`.
	Ref string
}

// IsExternal reports whether this extends ref is an external URL ref.
func (e ExtendsRef) IsExternal() bool { return e.Kind == RefURL }

// StacksDir is the canonical (forward-slash) location of shareable stack
// files inside a repo, under the catalog. Used by tooling when scanning a
// source for the stacks it publishes.
const StacksDir = DefaultRoot + "/stacks"
