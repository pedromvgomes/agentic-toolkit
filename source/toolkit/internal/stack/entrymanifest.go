package stack

import (
	"bytes"
	"io/fs"
	"os"
	"strings"

	"github.com/goccy/go-yaml"
	"go.pedromvgomes.dev/agentic-toolkit/backlog"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
)

// DefaultLocalRoot is the default value of `root:` when an entry manifest
// omits it — the convention root for the definitions only this repo uses,
// distinct from Stack's DefaultRoot (the catalog the repo publishes, and the
// convention root for bare-name lookups).
const DefaultLocalRoot = ".agentic-toolkit/definitions"

// DefaultContext is the file read as the repo's description when an entry
// manifest omits `context:`. Unlike a `context:` the manifest names, an
// absent default is not an error: a repo that has written no description
// renders without one.
const DefaultContext = ".agentic-toolkit/repo.md"

// EntryManifest is the deserialised entry manifest (.agentic-toolkit/manifest.yaml).
// Its category fields mean "scan root/<category>/ by convention"; its
// `root:`, `context:`, `memory:`, `platforms:` and `merge:` fields are native to the
// entry manifest alone and do not exist on Stack, which composes shared
// content pulled in via `extends:` rather than a consumer's own content and
// local scanning root.
type EntryManifest struct {
	Description string `yaml:"description,omitempty" agtkdoc:"One-line summary of this repo's entry manifest."`
	Root        string `yaml:"root,omitempty"        agtkdoc:"Convention root for locally-scanned definitions, relative to the repo root. Defaults to \".agentic-toolkit/definitions\"."`
	Context     string `yaml:"context,omitempty"     agtkdoc:"Path to one file of free-form repo description, relative to the repo root, rendered first as an instruction. Defaults to \".agentic-toolkit/repo.md\", which may be absent; a file named here must exist."`

	Stacks []ExtendsRef `yaml:"stacks,omitempty" agtkdoc:"Shared stacks to compose into this entry manifest. Applied in declared order; later entries override earlier ones. Each entry is an external URL (with .git/ boundary) or a local path (./...)."`

	Platforms []definitions.Platform `yaml:"platforms,omitempty" agtkdoc:"Rendering targets. Omit to render Claude Code only — today's behavior, unchanged. List additional platforms (e.g. codex) to also render their on-disk layout from the same definitions; each named platform must have a render adapter."`

	Memory *MemoryConfig `yaml:"memory,omitempty" agtkdoc:"Repo-resident memory store settings. The store's location is a fact about the consumer repo, not about a shareable stack."`

	Bump *BumpConfig `yaml:"bump,omitempty" agtkdoc:"Dependency-bump settings of this repo."`

	Merge *MergeConfig `yaml:"merge,omitempty" agtkdoc:"Settings for merging this repo's pull requests. A repository without this block is not merged by agtk."`
}

// DefaultBumpCooldownDays is the value of bump.cooldown_days when the entry
// manifest omits it. A struct tag cannot interpolate a constant, so the
// default is spelled out in BumpConfig as well.
const DefaultBumpCooldownDays = 7

// MaxBumpCooldownDays bounds bump.cooldown_days (100 years). A larger count
// overflows time.Duration when converted to nanoseconds and wraps negative,
// which would read as no cooldown at all.
const MaxBumpCooldownDays = 36500

// BumpConfig is the entry manifest's `bump:` block.
type BumpConfig struct {
	CooldownDays *int `yaml:"cooldown_days,omitempty" agtkdoc:"Minimum age in days a tag must have before a bump to it is accepted. Defaults to 7; 0 disables the cooldown; a negative value is refused. The age is the later of the commit's date and the annotated tag's date, and whoever made the commit or tag sets those dates, not the push, so any tag, annotated ones included, can pass."`

	Catalog string `yaml:"catalog,omitempty" agtkdoc:"Directory of this repo, relative to the repo root, that holds the catalog the bump scan reads. It must stay inside the repo: an absolute path or one that climbs out with .. is refused."`
}

// MergeConfig is the entry manifest's `merge:` block (ADR 0080).
type MergeConfig struct {
	Ceiling        string           `yaml:"ceiling"                   agtkdoc:"required;Highest risk level at which a pull request is merged: low or medium."`
	ReviewApp      string           `yaml:"review_app"                agtkdoc:"required;Slug of the GitHub App whose approval of the head a merge needs."`
	DangerousPaths []string         `yaml:"dangerous_paths,omitempty" agtkdoc:"Paths of this repo whose change forces a high rating, beside the ones that are dangerous in every repository."`
	Assessment     *MergeAssessment `yaml:"assessment,omitempty"      agtkdoc:"The model run that may raise a pull request's rating."`
}

// MergeAssessment is the `merge.assessment:` block.
type MergeAssessment struct {
	Provider string `yaml:"provider,omitempty" agtkdoc:"Coding-agent CLI that rates the pull request."`
	Model    string `yaml:"model,omitempty"    agtkdoc:"Model the provider runs."`
	Prompt   string `yaml:"prompt,omitempty"   agtkdoc:"Prompt file, relative to .agentic-toolkit/."`
}

func (c *MergeConfig) validate(filePath string) error {
	switch c.Ceiling {
	case "low", "medium":
	case "":
		return newErr(filePath, ErrMissingRequired, "merge.ceiling is required: low or medium")
	default:
		return newErr(filePath, ErrInvalidEntry, "merge.ceiling must be low or medium, got %q", c.Ceiling)
	}
	if c.ReviewApp == "" {
		return newErr(filePath, ErrMissingRequired, "merge.review_app is required")
	}
	if err := backlog.CheckAppSlug(c.ReviewApp); err != nil {
		return newErr(filePath, ErrInvalidEntry, "merge.review_app: %v", err)
	}
	return nil
}

// ParseMergeBytes reads only the `merge:` block of an entry manifest. Unknown
// keys elsewhere in the document are ignored, so a manifest written for another
// version of agtk still yields its merge settings; the block itself is decoded
// as strictly as ParseEntryManifestBytes decodes it. A document with no block,
// or a null one, returns nil and no error. filePath is only used in error
// messages, and an error inside the block carries no line or column.
func ParseMergeBytes(filePath string, raw []byte) (*MergeConfig, error) {
	var outer struct {
		Merge yaml.RawMessage `yaml:"merge"`
	}
	if err := yaml.Unmarshal(raw, &outer); err != nil {
		line, col := extractYAMLPos(err)
		return nil, &ParseError{
			Path: filePath, Line: line, Column: col, Kind: ErrYAMLSyntax,
			Message: cleanYAMLMessage(err), Wrapped: err,
		}
	}
	if len(outer.Merge) == 0 {
		return nil, nil
	}

	var c MergeConfig
	if err := yaml.UnmarshalWithOptions(outer.Merge, &c, yaml.Strict()); err != nil {
		return nil, &ParseError{
			Path: filePath, Kind: classifyYAMLError(err),
			Message: "merge: " + strings.TrimSpace(yamlPosRE.ReplaceAllString(cleanYAMLMessage(err), "")),
			Wrapped: err,
		}
	}
	if err := c.validate(filePath); err != nil {
		return nil, err
	}
	return &c, nil
}

// BumpCooldownDays returns the configured cooldown in days, or
// DefaultBumpCooldownDays when the entry manifest does not set one. 0 means
// the cooldown is disabled.
func (m *EntryManifest) BumpCooldownDays() int {
	if m.Bump == nil || m.Bump.CooldownDays == nil {
		return DefaultBumpCooldownDays
	}
	return *m.Bump.CooldownDays
}

// MemoryRoot returns the configured store root, or "" when the entry
// manifest does not set one (the caller then applies the default).
func (m *EntryManifest) MemoryRoot() string {
	if m.Memory == nil {
		return ""
	}
	return m.Memory.Root
}

// MemoryAgent returns the configured curation provider, or "" when the
// entry manifest names none.
//
// There is deliberately no default. Every other memory command is
// deterministic and free; this is the one that spends money and calls out to
// a CLI, so a repo that has not chosen a provider gets a refusal rather than
// a guess about which one it meant.
func (m *EntryManifest) MemoryAgent() string {
	if m.Memory == nil {
		return ""
	}
	return m.Memory.Agent
}

// EffectiveRoot returns Root if set, else DefaultLocalRoot.
func (m *EntryManifest) EffectiveRoot() string {
	if m.Root == "" {
		return DefaultLocalRoot
	}
	return m.Root
}

// EffectiveContext returns the context file to read and whether the manifest
// names it. explicit is false when Context is unset and the path is
// DefaultContext, which the caller skips rather than refuses when absent.
func (m *EntryManifest) EffectiveContext() (file string, explicit bool) {
	if m.Context == "" {
		return DefaultContext, false
	}
	return m.Context, true
}

// EffectivePlatforms returns Platforms if set, else a single-element slice
// naming Claude Code — omitting platforms: renders exactly what agtk has
// always rendered, with no behavior change for a manifest that never sets it.
func (m *EntryManifest) EffectivePlatforms() []definitions.Platform {
	if len(m.Platforms) == 0 {
		return []definitions.Platform{definitions.PlatformClaude}
	}
	return m.Platforms
}

// ParseEntryManifestFile reads and decodes an entry manifest from the local
// filesystem. Used by the CLI for the entry-point file (.agentic-toolkit/manifest.yaml).
func ParseEntryManifestFile(filePath string) (*EntryManifest, error) {
	raw, err := os.ReadFile(filePath) // #nosec G304 -- parses the entry manifest at the path the invoker named
	if err != nil {
		return nil, &ParseError{Path: filePath, Kind: ErrIO, Message: err.Error(), Wrapped: err}
	}
	return ParseEntryManifestBytes(filePath, raw)
}

// ParseEntryManifestBytes decodes raw YAML bytes into an EntryManifest. The
// path argument is only used in error messages; raw should be the entire
// file contents.
func ParseEntryManifestBytes(filePath string, raw []byte) (*EntryManifest, error) {
	if err := detectLegacyConfig(filePath, raw); err != nil {
		return nil, err
	}

	var m EntryManifest
	dec := yaml.NewDecoder(bytes.NewReader(raw), yaml.Strict())
	if err := dec.Decode(&m); err != nil {
		line, col := extractYAMLPos(err)
		kind := classifyYAMLError(err)
		return nil, &ParseError{
			Path:    filePath,
			Line:    line,
			Column:  col,
			Kind:    kind,
			Message: cleanYAMLMessage(err),
			Wrapped: err,
		}
	}

	for i := range m.Stacks {
		ref, err := ParseExtendsRef(m.Stacks[i].Raw)
		if err != nil {
			return nil, newErr(filePath, ErrInvalidExtends,
				"stacks[%d]: %v", i, err)
		}
		m.Stacks[i] = ref
	}

	for _, p := range m.Platforms {
		if !definitions.IsKnownPlatform(p) {
			return nil, newErr(filePath, ErrUnknownPlatform,
				"unknown platform %q in platforms (known: %v)", p, definitions.AllPlatforms)
		}
	}

	if m.Bump != nil && m.Bump.CooldownDays != nil && *m.Bump.CooldownDays > MaxBumpCooldownDays {
		return nil, newErr(filePath, ErrInvalidEntry,
			"bump.cooldown_days must be %d or less, got %d", MaxBumpCooldownDays, *m.Bump.CooldownDays)
	}
	if m.Bump != nil && m.Bump.CooldownDays != nil && *m.Bump.CooldownDays < 0 {
		return nil, newErr(filePath, ErrInvalidEntry,
			"bump.cooldown_days must be 0 or greater, got %d", *m.Bump.CooldownDays)
	}
	if m.Bump != nil && m.Bump.Catalog != "" && (strings.Contains(m.Bump.Catalog, `\`) || !fs.ValidPath(m.Bump.Catalog) || m.Bump.Catalog == ".") {
		return nil, newErr(filePath, ErrInvalidEntry,
			"bump.catalog must be a forward-slash relative path inside the repo, got %q", m.Bump.Catalog)
	}

	if m.Merge != nil {
		if err := m.Merge.validate(filePath); err != nil {
			return nil, err
		}
	}

	return &m, nil
}
