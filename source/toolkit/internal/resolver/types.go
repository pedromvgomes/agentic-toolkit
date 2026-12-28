// Package resolver walks a parsed entry manifest's stack DAG against a
// SourceProvider and produces a Plan: every source that was touched, every
// definition that resolved, and any diagnostics worth surfacing.
//
// Model:
//
//   - The entry-point file is an entry manifest (.agentic-toolkit/
//     manifest.yaml in a consumer repo). It composes stacks through
//     `stacks:` and contributes its own definitions by convention, from
//     <root>/<category-dir>/; every path it names is relative to the
//     project root, the directory holding .agentic-toolkit/.
//   - Each stack has an `extends:` list of other stacks (URL or local path),
//     applied in declared order; depth-first post-order overlay means
//     children's entries apply before the importing stack's own entries.
//   - Per-category lists (skills, agents, …) hold EntryRefs in three
//     shapes: bare name (resolved under <root>/<plural>/<name>... in the
//     stack file's source), local path (./… relative to that source), and
//     external URL (with `.git/` boundary).
//   - Override semantics: same (category, name) pair = later wins. What the
//     entry manifest's own root holds wins over every stack it composes;
//     only an ephemeral stack (ResolveWith) is applied after it.
//
// The lockfile pins every URL the resolver touched: stack files reached
// via `stacks:`/`extends:` and external definition sources reached via
// per-category URL entries.
package resolver

import (
	"fmt"
	"io/fs"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// Plan is the resolver's primary output. It is in-memory only — see
// Plan.Lockfile for the persisted projection.
type Plan struct {
	// EntryManifest is the entry manifest that produced this plan.
	// Adapters that need ordering information consume StackOrder; the
	// manifest itself is exposed for the fields only it carries (memory:,
	// platforms:) and for round-trip use.
	EntryManifest *stack.EntryManifest

	// StackOrder is the depth-first post-order list of stack identifiers
	// the resolver visited. Index 0 is the deepest-first child; the
	// entry-point itself (identifier "") comes after its own closure, and
	// only the closures of Ephemeral stacks follow it. Used by adapters
	// for last-wins tiebreaking on contributions from different stacks
	// (e.g. settings.json top-level keys).
	StackOrder []string

	// Sources is every source the resolver touched, in the deterministic
	// order: stacks first (in visit order), then definition sources sorted
	// by (URL, Ref).
	Sources []PlannedSource

	// Definitions is the deduped, ordered list of definitions to render.
	// One entry per (Category, Name); ordering is alphabetical by
	// (Category, Name). Override losers do not appear here — see
	// Diagnostics for who lost to whom.
	Definitions []PlannedDefinition

	// Diagnostics captures non-fatal observations: dedupe overrides and
	// implicit-source classifications. Empty when nothing of note
	// happened.
	Diagnostics []Diagnostic

	// Ephemeral is every ephemeral stack the plan resolved over the entry
	// manifest, in the order they were given. Their closures follow the
	// entry manifest's "" in StackOrder, in the same order, so a later one
	// wins every order-dependent merge. Empty for a plain resolve.
	Ephemeral []PlannedEphemeral
}

// EphemeralStack is an Ephemeral Stack handed to ResolveWith: a stack file
// at Path inside FS, resolved for one render only. Display is how the
// person named it, which errors and the Plan report since the resolver
// sees only FS.
//
// FS is the stack's root: a bare name and `root:` resolve under it as for
// any stack, and a path that climbs out of it is refused.
//
// Provider resolves every ref the stack's closure reaches, lock-first and
// live on a miss when it can resolve live; nil means the provider the entry
// manifest is resolved through. The entry manifest's walk never sees it, so
// a provider that can resolve live given here reaches no ref the entry
// manifest composes. A stack named by URL is fetched live by the caller
// whatever the lockfile pins, and arrives as FS with Source set.
//
// Source is the source FS was fetched from when the stack was named by URL:
// the stack is recorded among the Plan's sources, and every definition it
// yields carries that source. Its zero value is a local file, whose
// definitions carry no source.
type EphemeralStack struct {
	FS       fs.FS
	Path     string
	Display  string
	Provider SourceProvider
	Source   EphemeralSource
}

// EphemeralSource is the source an ephemeral stack named by URL was fetched
// from: URL is the repository, without the stack's path inside it, and Ref,
// SHA and Live are what the provider resolved.
type EphemeralSource struct {
	URL  string
	Ref  string
	SHA  string
	Live bool
}

// PlannedEphemeral records one resolved ephemeral stack.
type PlannedEphemeral struct {
	// Display is EphemeralStack.Display, unchanged.
	Display string

	// Identifier is the stack file's own identifier in StackOrder.
	Identifier string

	// Closure is the identifiers of the stack and every stack its
	// `extends:` reach, in the order they appear in StackOrder; the last is
	// Identifier. Each one starts with "with[<index>]:", so none of them
	// aliases an identifier the entry manifest's closure or another
	// ephemeral stack uses.
	Closure []string
}

// IsEphemeral reports whether id identifies a stack in some ephemeral
// stack's closure.
func (p *Plan) IsEphemeral(id string) bool {
	for _, e := range p.Ephemeral {
		for _, c := range e.Closure {
			if c == id {
				return true
			}
		}
	}
	return false
}

// EphemeralCollisions is the override diagnostics an ephemeral stack's win
// produced over a different definition: the collisions a render reports.
// An override whose loser is the same definition from the same source is
// left out — an ephemeral stack re-applying a closure the entry manifest
// already composes displaces its own earlier copy, which changes nothing.
func (p *Plan) EphemeralCollisions() []Diagnostic {
	var out []Diagnostic
	for _, d := range p.Diagnostics {
		if d.Kind == DiagOverride && !d.SameDefinition && p.IsEphemeral(d.StackName) {
			out = append(out, d)
		}
	}
	return out
}

// SourceKind classifies how a source ended up in the plan.
type SourceKind int

const (
	// SourceStack is a stack manifest source pulled in via `extends:`.
	SourceStack SourceKind = iota
	// SourceDefinition is a source reached via a per-category URL entry
	// in some stack.
	SourceDefinition
)

func (k SourceKind) String() string {
	switch k {
	case SourceStack:
		return "stack"
	case SourceDefinition:
		return "definition"
	}
	return "unknown"
}

// PlannedSource is a fully-pinned source entry in the plan. One (URL, Ref)
// appears once per commit it was read at.
//
// Live is ResolvedRef.Live: the commit was resolved against the remote for
// this run, and no lockfile names it.
type PlannedSource struct {
	URL  string
	Ref  string
	SHA  string
	Kind SourceKind
	Live bool
	// Default reports that a reference naming no ref resolved to this source.
	Default bool
}

// PlannedDefinition is a single resolved definition ready for downstream
// rendering. The parsed Definition carries every category-specific field;
// SourceURL/SourceRef key into Plan.Sources for provenance.
type PlannedDefinition struct {
	Category   definitions.Category
	Name       string
	Definition definitions.Definition

	// SourceURL/SourceRef identify the source the definition was loaded
	// from. For external entries this is the URL the consumer wrote;
	// for local/bare entries it is the URL of the stack file's source
	// (or empty when loaded from the entry-point's local FS).
	SourceURL string
	SourceRef string

	// SourceSHA and SourceLive are the commit SourceURL was read at and
	// whether it was resolved live, which with SourceURL/SourceRef key into
	// Plan.Sources: one (URL, Ref) can stand at two commits in one plan.
	// Both are empty when SourceURL is.
	SourceSHA  string
	SourceLive bool

	// StackName identifies the stack whose entry caused this definition
	// to win the dedupe pass. For external stacks, this is the URL+ref
	// (matching an entry in Plan.StackOrder); for the entry manifest —
	// including everything scanned under its root — it is the empty string.
	StackName string

	// IsContext marks the instruction the entry manifest's `context:` file
	// produced. It carries the entry manifest's own StackName like every
	// other scanned definition, so this is what tells the two apart.
	IsContext bool

	// Scanned marks a definition the entry manifest's convention root
	// produced rather than a stack entry. Only a scan sets it: an empty
	// StackName also identifies a stack resolved on its own (ResolveStack),
	// whose entries are declared and ordered, not found on disk.
	Scanned bool

	// EntryPath is the fs-relative path inside the source's filesystem to
	// the entry-point file that was parsed. For local refs this is
	// "<root>/<plural>/<name>..." in the stack's source FS. For external
	// bundle refs (skill, agent) this is "SKILL.md" or "AGENT.md" — the
	// source filesystem is rooted at the bundle directory itself. For
	// external file refs this is the filename basename.
	EntryPath string

	// SourceFS is the filesystem the entry was parsed from. Adapters
	// consume this for bundle companion-file copy: walk
	// path.Dir(EntryPath) and copy every file except EntryPath itself.
	// For file categories there is nothing to copy; the field is still
	// populated for uniformity.
	SourceFS fs.FS

	// SourceDir is, for a bundle, the path inside RepoFS that SourceFS is
	// rooted at: a name p in SourceFS is path.Join(SourceDir, p) in RepoFS.
	// A companion that is a symbolic link is resolved in RepoFS through it,
	// so a link to a sibling bundle's file resolves inside the repository
	// rather than at the edge of its own bundle. It is empty for a
	// definition that is not a bundle, and for a bundle whose SourceFS is
	// RepoFS itself.
	SourceDir string

	// RepoFS is the root of the repository the definition was read from, at
	// its pinned commit: the tree an action's `from` is resolved in. For a
	// definition from a stack in the consumer's own checkout it is the
	// filesystem holding the entry manifest.
	RepoFS fs.FS

	// Actions are the copy actions the stack entry declared, in order.
	// Only a skill entry carries any.
	Actions []stack.Action

	// Fallbacks holds, for each platform this definition's platforms:
	// allowlist excludes, the definition it overrode that does target that
	// platform — the most recent one. A render for such a platform uses
	// the fallback in this definition's place, so narrowing a winner to
	// some platforms does not take the (category, name) away from the
	// rest. Nil when the winner targets every platform anything it
	// displaced did; a fallback's own Fallbacks is always nil.
	Fallbacks map[definitions.Platform]PlannedDefinition
}

// DiagnosticKind enumerates the structured diagnostics the resolver emits.
type DiagnosticKind int

const (
	// DiagOverride: a (category, name) collision was resolved by
	// "last entry wins". The losing entry's source is recorded for
	// transparency.
	DiagOverride DiagnosticKind = iota
	// DiagImplicitSource: an entry pulled in a source that is not the
	// stack's own source. The implicit source is locked like any other;
	// the diagnostic is purely informational.
	DiagImplicitSource
	// DiagPulledRequirement: a definition declared a `requires:` that no
	// stack listed, so the resolver added it. Informational, like
	// DiagImplicitSource — the same relationship one level down, and
	// resolved the same way.
	DiagPulledRequirement
	// DiagUnresolvedRequirement: a `requires:` names something that could
	// not be resolved. Not fatal: the reference usually lives in a
	// definition the consumer does not own, and failing their sync over
	// somebody else's metadata is worse than rendering without it.
	DiagUnresolvedRequirement
	// DiagUnreadInclude: resolving a stack's review notes left a URL entry
	// unread, listed after the entry that met one of the notes' includes and
	// not named for it. A `name:` in that entry declaring the include would
	// replace, in a render, the rule the review holds; only reading it could
	// tell, and the review reads no source no include is named in.
	DiagUnreadInclude
)

func (k DiagnosticKind) String() string {
	switch k {
	case DiagOverride:
		return "override"
	case DiagImplicitSource:
		return "implicit_source"
	case DiagPulledRequirement:
		return "pulled_requirement"
	case DiagUnresolvedRequirement:
		return "unresolved_requirement"
	case DiagUnreadInclude:
		return "unread_include"
	}
	return "unknown"
}

// Diagnostic is a structured non-fatal observation. The Message field
// always carries a human-readable summary; the typed fields let CLIs and
// tests branch without parsing strings.
type Diagnostic struct {
	Kind    DiagnosticKind
	Message string

	// Category and Name are populated for DiagOverride, and for both
	// requirement diagnostics, where they identify the definition that
	// declared the requirement rather than the requirement itself. For
	// DiagUnreadInclude they name the include the unread entry could replace.
	Category definitions.Category
	Name     string

	// SourceURL is populated for both kinds. For DiagOverride it is the
	// loser's source URL (the winner is reflected in
	// PlannedDefinition.SourceURL). For DiagImplicitSource it is the
	// implicit source's URL.
	SourceURL string

	// StackName is the stack whose entry generated this diagnostic.
	StackName string

	// OverriddenStack is, for DiagOverride, the identifier of the stack the
	// losing definition came from.
	OverriddenStack string

	// SameDefinition is, for DiagOverride, whether the loser is the same
	// file from the same source as the winner: the same URL and ref, or the
	// same local filesystem, at the same path. It is true when one closure
	// is applied twice and its second application displaces its first.
	SameDefinition bool

	// KeptFor is, for DiagOverride, the platforms the winner's platforms:
	// allowlist excludes and an earlier definition still renders for: the
	// winner's PlannedDefinition.Fallbacks, in AllPlatforms order.
	KeptFor []definitions.Platform
}

// EffectivePlatforms returns the rendering targets for this plan. A Plan
// built by ResolveStack has no entry manifest to read platforms: from, and
// falls back to the same Claude-only default an unset platforms: field gets.
func (p *Plan) EffectivePlatforms() []definitions.Platform {
	if p.EntryManifest == nil {
		return []definitions.Platform{definitions.PlatformClaude}
	}
	return p.EntryManifest.EffectivePlatforms()
}

// Lockfile projects the plan to its persisted form.
//
// A Live source is left out: no lockfile names it, and writing it would pin a
// commit only one run resolved. Two sources sharing a (URL, Ref) at different
// commits are refused, because a lockfile pins one commit per (URL, Ref) and
// a reader of both rows keeps one of them and serves every definition read at
// the other from the wrong commit.
func (p *Plan) Lockfile() (*lockfile.Lockfile, error) {
	type urlRef struct{ URL, Ref string }
	out := &lockfile.Lockfile{Version: lockfile.Version}
	out.Sources = make([]lockfile.ResolvedSource, 0, len(p.Sources))
	pinned := make(map[urlRef]string, len(p.Sources))
	for _, s := range p.Sources {
		if s.Live {
			continue
		}
		k := urlRef{URL: s.URL, Ref: s.Ref}
		if sha, ok := pinned[k]; ok {
			if sha != s.SHA {
				return nil, fmt.Errorf("lockfile: %s@%s resolved to two commits in one plan, %s and %s", s.URL, s.Ref, sha, s.SHA)
			}
			continue
		}
		pinned[k] = s.SHA
		out.Sources = append(out.Sources, lockfile.ResolvedSource{
			URL:     s.URL,
			Ref:     s.Ref,
			SHA:     s.SHA,
			Default: s.Default,
		})
	}
	// A url's only row answers a reference naming no ref without the mark.
	rows := map[string]int{}
	for _, s := range out.Sources {
		rows[s.URL]++
	}
	for i, s := range out.Sources {
		out.Sources[i].Default = s.Default && rows[s.URL] > 1
	}
	return out, nil
}
