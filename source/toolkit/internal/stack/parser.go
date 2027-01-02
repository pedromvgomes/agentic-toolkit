package stack

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
)

// ParseFile reads and decodes a stack manifest from the local filesystem.
// Used by the CLI for the entry-point file (.agentic-toolkit/manifest.yaml).
func ParseFile(filePath string) (*Stack, error) {
	raw, err := os.ReadFile(filePath) // #nosec G304 -- parses the stack file at the path the invoker named
	if err != nil {
		return nil, &ParseError{Path: filePath, Kind: ErrIO, Message: err.Error(), Wrapped: err}
	}
	return ParseBytes(filePath, raw)
}

// ParseInFS reads and decodes a stack manifest at fsPath inside fsys. Used
// by the resolver when loading stacks pulled in via `extends:`.
func ParseInFS(fsys fs.FS, fsPath string) (*Stack, error) {
	fsPath = path.Clean(filepath.ToSlash(fsPath))
	raw, err := fs.ReadFile(fsys, fsPath)
	if err != nil {
		return nil, &ParseError{Path: fsPath, Kind: ErrIO, Message: err.Error(), Wrapped: err}
	}
	return ParseBytes(fsPath, raw)
}

// ParseBytes decodes raw YAML bytes into a Stack. The path argument is
// only used in error messages; raw should be the entire file contents.
func ParseBytes(filePath string, raw []byte) (*Stack, error) {
	if err := detectLegacyConfig(filePath, raw); err != nil {
		return nil, err
	}
	if err := detectRepoOnlyFields(filePath, raw); err != nil {
		return nil, err
	}

	var s Stack
	dec := yaml.NewDecoder(bytes.NewReader(raw), yaml.Strict())
	if err := dec.Decode(&s); err != nil {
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

	for i := range s.Extends {
		ref, err := ParseExtendsRef(s.Extends[i].Raw)
		if err != nil {
			return nil, newErr(filePath, ErrInvalidExtends,
				"extends[%d]: %v", i, err)
		}
		s.Extends[i] = ref
	}

	for _, cat := range definitions.AllCategories {
		entries := s.entriesPtr(cat)
		if entries == nil {
			continue
		}
		for i := range *entries {
			entry := (*entries)[i]
			if entry.shapeErr != nil {
				return nil, newErr(filePath, ErrInvalidAction,
					"%s[%d]: %v", cat.CategoryDir(), i, entry.shapeErr)
			}
			parsed, err := ParseEntryRef(entry.Raw, cat)
			if err != nil {
				return nil, newErr(filePath, ErrInvalidEntry,
					"%s[%d]: %v", cat.CategoryDir(), i, err)
			}
			if len(entry.Actions) > 0 {
				if cat != definitions.CategorySkill {
					return nil, newErr(filePath, ErrInvalidAction,
						"%s[%d]: %s is valid only on skills, whose rendered form is a directory", cat.CategoryDir(), i, ActionsKey)
				}
				parsed.Actions = entry.Actions
			}
			(*entries)[i] = parsed
		}
	}

	return &s, nil
}

// entriesPtr returns a pointer to the per-category slice on s, so the
// parser can mutate the parsed entries in place.
func (s *Stack) entriesPtr(cat definitions.Category) *[]EntryRef {
	switch cat {
	case definitions.CategorySkill:
		return &s.Skills
	case definitions.CategoryAgent:
		return &s.Agents
	case definitions.CategoryRule:
		return &s.Rules
	case definitions.CategoryInstruction:
		return &s.Instructions
	case definitions.CategoryCommand:
		return &s.Commands
	case definitions.CategoryHook:
		return &s.Hooks
	case definitions.CategoryMCP:
		return &s.MCP
	case definitions.CategorySetting:
		return &s.Settings
	case definitions.CategoryWorkflow:
		return &s.Workflows
	case definitions.CategoryReviewNote:
		return &s.ReviewNotes
	}
	return nil
}

// UnmarshalYAML reads each entry as a string or as a mapping
// `{ref: <string>, actions: [<action>...]}`, and stashes the reference in
// EntryRef.Raw. The full parse (Kind/Name/Path/URL/Ref) and the report of a
// malformed mapping run in ParseBytes after the strict-decode pass so we can
// attach category context to errors.
func (e *EntryRef) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var v any
	if err := unmarshal(&v); err != nil {
		return fmt.Errorf("entry must be a string or a mapping: %w", err)
	}
	out, err := entryFromDecoded(v)
	if err != nil {
		return err
	}
	*e = out
	return nil
}

// UnmarshalYAML reads each extends entry as a string. The full parse runs
// later; see EntryRef.UnmarshalYAML for the same pattern.
func (e *ExtendsRef) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var s string
	if err := unmarshal(&s); err != nil {
		return fmt.Errorf("extends entry must be a string: %w", err)
	}
	e.Raw = s
	return nil
}

// ParseEntryRef parses one per-category entry string into an EntryRef.
// Disambiguation, in order:
//
//   - starts with `./` or `/` → Path ref, taken as written, `#` included
//   - contains `.git/` before any `#` → URL ref (with optional `@<ref>`),
//     taken as written, `#` included
//   - contains `#` before its `@<ref>` → catalog reference
//     `<repo>.git#<name>[@<ref>]`, a URL ref into
//     `<repo>.git/.agentic-toolkit/catalog/<category dir>/<name>`; a `#` in
//     any other shape is refused
//   - ends at `.git` → refused: it names a repository and nothing in it
//   - starts with a known provider host (github.com/, bitbucket.org/,
//     codeberg.org/) followed by at least owner/repo → URL ref, with the
//     `.git/` boundary inferred. Lets users write the natural form they
//     copy out of a browser.
//   - otherwise → Bare name
//
// `cat` gives the catalog directory a `#` reference expands into, and
// decides whether '/' inside a bare or catalog name is permitted (commands
// accept nested namespacing; everything else is a single segment).
func ParseEntryRef(raw string, cat definitions.Category) (EntryRef, error) {
	if raw == "" {
		return EntryRef{}, fmt.Errorf("entry is empty")
	}
	out := EntryRef{Raw: raw}

	rr, err := parseRemoteRef(raw, cat.CategoryDir(), cat == definitions.CategoryCommand)
	if err != nil {
		return EntryRef{}, err
	}
	if rr != nil {
		out.Kind = RefURL
		out.URL = rr.url
		out.Ref = rr.ref
		return out, nil
	}

	if strings.HasPrefix(raw, "./") || strings.HasPrefix(raw, "/") {
		out.Kind = RefPath
		out.Path = path.Clean(filepath.ToSlash(raw))
		if out.Path == "" || out.Path == "." {
			return EntryRef{}, fmt.Errorf("path entry %q resolves to empty", raw)
		}
		return out, nil
	}

	if err := validateBareName(raw, cat); err != nil {
		return EntryRef{}, err
	}
	out.Kind = RefBare
	out.Name = raw
	return out, nil
}

// ParseExtendsRef parses one entry from a stack's `extends:` list or an
// entry manifest's `stacks:` list. Only URL and Path forms are valid — bare
// names are rejected, since the convention root is for definition lookups,
// not stack imports.
//
// A catalog reference `<repo>.git#<name>[@<ref>]` expands into the catalog's
// stacks directory, `<repo>.git/.agentic-toolkit/catalog/stacks/<name>`.
// Provider auto-split applies the same way as ParseEntryRef: an entry
// like `github.com/owner/repo/.agentic-toolkit/catalog/stacks/foo.yaml` is accepted and the
// `.git/` boundary is inferred.
func ParseExtendsRef(raw string) (ExtendsRef, error) {
	if raw == "" {
		return ExtendsRef{}, fmt.Errorf("extends entry is empty")
	}
	out := ExtendsRef{Raw: raw}

	rr, err := parseRemoteRef(raw, catalogStacksDir, false)
	if err != nil {
		return ExtendsRef{}, err
	}
	if rr != nil {
		out.Kind = RefURL
		out.URL = rr.url
		out.Ref = rr.ref
		return out, nil
	}

	if strings.HasPrefix(raw, "./") || strings.HasPrefix(raw, "/") {
		out.Kind = RefPath
		out.Path = path.Clean(filepath.ToSlash(raw))
		if out.Path == "" || out.Path == "." {
			return ExtendsRef{}, fmt.Errorf("path extends entry %q resolves to empty", raw)
		}
		return out, nil
	}

	if hint := providerURLHint(raw); hint != "" {
		return ExtendsRef{}, fmt.Errorf("extends entry %q looks like a URL but is missing the %q boundary. Did you mean %q? Bare names are not permitted in extends", raw, gitBoundary, hint)
	}
	return ExtendsRef{}, fmt.Errorf("extends entry %q must be a URL (containing %q), a catalog reference (%s) or a local path (./ or /); bare names are not permitted in extends", raw, gitBoundary, catalogRefForm)
}

// remoteRef is an entry that names something in a remote repository: its
// URL, with any catalog reference expanded, and its `@<ref>`.
type remoteRef struct {
	url, ref string
}

// parseRemoteRef reads raw as a reference into a remote repository. It
// returns nil and no error when raw is a local path or a bare name, for the
// caller to read as one. dir is the catalog directory a `#` reference
// expands into and nested whether a name there may contain '/'.
//
// The `@<ref>` is split off first, so it is always the last part of an
// entry: in `repo.git@v1#name` the ref is `v1#name` and what is left names
// the repository alone, which is refused.
//
// `#` is the catalog mark only in an entry that is neither a local path nor
// a long form with `.git/` before its first `#`: a directory or file name
// may contain `#`, and those two forms take it as part of the path. Every
// other entry with a `#` goes to checkCatalogRef, which refuses what is not
// a catalog reference; `github.com/owner/repo#x` is refused there rather
// than reaching the provider shorthand, which would read it as a repository
// named `repo#x`.
func parseRemoteRef(raw, dir string, nested bool) (*remoteRef, error) {
	base, ref := splitAtRef(raw)

	if isCatalogRef(raw, base) {
		if err := checkCatalogRef(raw, base, nested); err != nil {
			return nil, err
		}
		repo, name, _ := strings.Cut(base, catalogMark)
		return &remoteRef{url: catalogRefURL(repo, name, dir), ref: ref}, nil
	}

	if strings.HasPrefix(raw, "./") || strings.HasPrefix(raw, "/") {
		return nil, nil
	}

	if strings.Contains(raw, gitBoundary) {
		if base == "" {
			return nil, fmt.Errorf("URL entry %q has empty url", raw)
		}
		if repo, _, ok := strings.Cut(base, gitBoundary); ok && strings.HasSuffix(repo, gitSuffix) {
			return nil, fmt.Errorf("URL entry %q names a repository ending in %q; the repository URL ends at a single %q", raw, gitSuffix+gitSuffix, gitSuffix)
		}
		return &remoteRef{url: base, ref: ref}, nil
	}

	if strings.HasSuffix(base, gitSuffix) {
		return nil, fmt.Errorf("%q names a repository and nothing in it; name an entry of its catalog as %s, or a path in it as <repo>.git/<path>[@<ref>]", raw, catalogRefForm)
	}

	if normalised, ok := inferProviderURL(raw); ok {
		url, ref := splitAtRef(normalised)
		return &remoteRef{url: url, ref: ref}, nil
	}
	return nil, nil
}

// isCatalogRef reports whether `#` in raw, whose `@<ref>` leaves base, is
// the catalog mark: base contains `#`, raw is not a local path, and no
// `.git/` comes before the first `#`.
func isCatalogRef(raw, base string) bool {
	if strings.HasPrefix(raw, "./") || strings.HasPrefix(raw, "/") {
		return false
	}
	repo, _, found := strings.Cut(base, catalogMark)
	return found && !strings.Contains(repo, gitBoundary)
}

// checkCatalogRef refuses a `<repo>.git#<name>` half of a catalog
// reference, its `@<ref>` already split off, that is not one: a repository
// URL not ending in a single `.git`, an empty repository URL, a missing or
// malformed name, or a nested name where nested is false. raw is the entry
// as written, for the refusal to quote.
func checkCatalogRef(raw, base string, nested bool) error {
	repo, name, _ := strings.Cut(base, catalogMark)
	stem := strings.TrimSuffix(repo, gitSuffix)
	switch {
	case !strings.HasSuffix(repo, gitSuffix):
		if strings.Contains(repo, "/") {
			return fmt.Errorf("%q puts %q after something other than a repository URL ending in %q; a catalog entry is written %s. Did you mean %q?", raw, catalogMark, gitSuffix, catalogRefForm, repo+gitSuffix+catalogMark+name)
		}
		return fmt.Errorf("%q puts %q after something other than a repository URL ending in %q; a catalog entry is written %s", raw, catalogMark, gitSuffix, catalogRefForm)
	case stem == "" || strings.HasSuffix(stem, "/"):
		return fmt.Errorf("%q has no repository URL before %q; a catalog entry is written %s", raw, gitSuffix+catalogMark, catalogRefForm)
	case strings.HasSuffix(stem, gitSuffix):
		return fmt.Errorf("%q names a repository ending in %q; a catalog entry is written %s, with a single %q", raw, gitSuffix+gitSuffix, catalogRefForm, gitSuffix)
	}

	if name == "" {
		return fmt.Errorf("%q names no catalog entry after %q; a catalog entry is written %s", raw, catalogMark, catalogRefForm)
	}
	if strings.Contains(name, catalogMark) {
		return fmt.Errorf("%q has more than one %q; a catalog entry is written %s", raw, catalogMark, catalogRefForm)
	}
	if !nested && strings.Contains(name, "/") {
		return fmt.Errorf("%q: catalog name %q cannot contain '/'; only commands support nested names like 'group/cmd'", raw, name)
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%q: catalog name %q contains invalid segment %q", raw, name, seg)
		}
	}
	return nil
}

// catalogRefURL expands a catalog reference into
// `<repo>.git/.agentic-toolkit/catalog/<dir>/<name>`. The expansion is fixed
// and never read from the remote repository's manifest, so the short and the
// long form are one URL, one stack identifier and one pin, and interpreting a
// reference costs no fetch. A repository that keeps its catalog elsewhere is
// referenced by the long form.
func catalogRefURL(repo, name, dir string) string {
	return repo + "/" + definitions.DefinitionsDir + "/" + dir + "/" + name
}

// catalogMark separates a repository URL from the name of an entry in that
// repository's catalog.
const catalogMark = "#"

// catalogRefForm is how a refusal spells the catalog reference.
const catalogRefForm = "<repo>.git#<name>[@<ref>]"

// catalogStacksDir is the directory of a catalog that holds its stacks, and
// the one a `#` reference in `extends:` or `stacks:` expands into.
const catalogStacksDir = "stacks"

// gitSuffix ends a repository URL that names its `.git` explicitly.
const gitSuffix = ".git"

// gitBoundary is the explicit separator between a git repository URL and
// an in-repo path. Mirrors source/toolkit/internal/sourcestore/url.go.
const gitBoundary = ".git/"

// splitAtRef splits at the rightmost '@', returning (left, right). If no
// '@' is present, returns (s, ""). `@HEAD` is the default branch, which is
// what naming no ref means everywhere past the parser, so it returns "" too.
func splitAtRef(s string) (left, right string) {
	left, right = s, ""
	if i := strings.LastIndex(s, "@"); i >= 0 {
		left, right = s[:i], s[i+1:]
	}
	if right == "HEAD" {
		right = ""
	}
	return left, right
}

// validateBareName enforces per-category name shape on a bare entry name.
// Commands accept nested names like "group/cmd"; every other category
// must be a single segment with no '/' separators.
//
// When the input looks like it was meant to be a URL (host with a dot
// before the first '/'), the error includes a corrected suggestion so
// the user doesn't have to dig through docs to figure out what '.git/'
// is for.
func validateBareName(name string, cat definitions.Category) error {
	if name == "" {
		return fmt.Errorf("bare name is empty")
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") {
		return fmt.Errorf("bare name %q must not start or end with '/'", name)
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("bare name %q contains invalid segment %q", name, seg)
		}
	}
	if cat != definitions.CategoryCommand && strings.Contains(name, "/") {
		if _, ok := inferProviderURL(name); ok {
			// Should never reach here — ParseEntryRef auto-splits these
			// before validateBareName runs. Kept as a defensive guard.
			return fmt.Errorf("internal error: provider URL %q reached bare-name validation", name)
		}
		if hint := providerURLHint(name); hint != "" {
			return fmt.Errorf("%s name %q looks like a URL but is missing the %q boundary that separates the repo URL from the in-repo path. Add %q after the repo name — for example: %q", cat, name, gitBoundary, gitBoundary, hint)
		}
		return fmt.Errorf("%s name %q cannot contain '/'; only commands support nested names like 'group/cmd'", cat, name)
	}
	return nil
}

// knownProviderHosts lists the git hosts where the repo URL is
// conventionally exactly host/owner/repo. For these, agtk infers the
// `.git/` boundary so users can copy the form they see in a browser.
//
// gitlab.com is intentionally excluded because nested groups
// (gitlab.com/group/subgroup/repo) make owner/repo segment-counting
// ambiguous; gitlab users still need an explicit `.git/`.
var knownProviderHosts = []string{
	"github.com",
	"bitbucket.org",
	"codeberg.org",
}

// inferProviderURL returns a normalised URL — with an explicit `.git/`
// boundary inserted after owner/repo — when raw starts with a known
// provider host followed by at least owner/repo. The optional `@<ref>`
// suffix is preserved. Returns ("", false) for inputs that don't match,
// and for a repo segment already ending in `.git`, which appending the
// boundary would turn into `.git.git`.
func inferProviderURL(raw string) (string, bool) {
	base, ref := splitAtRef(raw)
	for _, host := range knownProviderHosts {
		prefix := host + "/"
		if !strings.HasPrefix(base, prefix) {
			continue
		}
		rest := base[len(prefix):]
		owner, afterOwner, hasOwner := strings.Cut(rest, "/")
		if !hasOwner || owner == "" {
			return "", false
		}
		repo, sub, _ := strings.Cut(afterOwner, "/")
		if repo == "" || strings.HasSuffix(repo, gitSuffix) {
			return "", false
		}
		out := host + "/" + owner + "/" + repo + ".git"
		if sub != "" {
			out += "/" + sub
		}
		if ref != "" {
			out += "@" + ref
		}
		return out, true
	}
	return "", false
}

// providerURLHint returns a "did you mean…" suggestion for inputs that
// look like a URL but are missing the `.git/` boundary. For known
// providers we can build the exact corrected form via inferProviderURL;
// for any other host-shaped input (a '.' before the first '/') we fall
// back to a generic instruction.
func providerURLHint(raw string) string {
	if normalised, ok := inferProviderURL(raw); ok {
		return normalised
	}
	if firstSlash := strings.Index(raw, "/"); firstSlash > 0 {
		host := raw[:firstSlash]
		if strings.Contains(host, ".") {
			rest := raw[firstSlash+1:]
			owner, after, hasOwner := strings.Cut(rest, "/")
			if hasOwner && owner != "" {
				repo, sub, _ := strings.Cut(after, "/")
				if repo != "" && sub != "" {
					return host + "/" + owner + "/" + repo + ".git/" + sub
				}
			}
		}
	}
	return ""
}

// ===== legacy-format detection =====

// detectLegacyConfig returns a friendly error if the file looks like a v1
// consumer config or v1 preset (uses `source:`, `presets:`, `externals:`,
// or `definitions:` as a top-level field). Detection runs before strict
// YAML decode so users see a migration hint rather than an unknown-field
// error. The message names no v2 type: both a stack and an entry manifest
// call this, and neither is what a v1 field belongs to.
func detectLegacyConfig(filePath string, raw []byte) error {
	for _, key := range legacyTopLevelKeys {
		if topLevelKeyRE(key).Match(raw) {
			return newErr(filePath, ErrLegacyConfig,
				"%q is a v1 schema field; this file uses the v2 schema. See docs/MIGRATION.md to upgrade.", key)
		}
	}
	return nil
}

var legacyTopLevelKeys = []string{"source", "presets", "externals", "definitions"}

// detectRepoOnlyFields returns a friendly error if a stack sets `platforms:`,
// `memory:` or `merge:` at the top level. Each is a repo property — where to
// render, where the memory store lives and what may be merged — and belongs
// only on the entry manifest (.agentic-toolkit/manifest.yaml), never on a
// shareable stack. Runs before strict decode, alongside detectLegacyConfig, so
// the error names the field instead of surfacing as a generic unknown-field
// failure.
func detectRepoOnlyFields(filePath string, raw []byte) error {
	for _, key := range repoOnlyTopLevelKeys {
		if topLevelKeyRE(key).Match(raw) {
			return newErr(filePath, ErrRepoOnlyField,
				"%q is a repo property; set it in the entry manifest (.agentic-toolkit/manifest.yaml), not in a stack.", key)
		}
	}
	return nil
}

var repoOnlyTopLevelKeys = []string{"platforms", "memory", "merge"}

// topLevelKeyRE returns a regex matching `<key>:` at column zero of any
// line, ignoring lines inside YAML block scalars is not perfect — but the
// keys we look for never appear at column zero outside top-level position
// in a stack file.
func topLevelKeyRE(key string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(key) + `\s*:`)
}

// ===== YAML error helpers =====

func classifyYAMLError(err error) ErrorKind {
	msg := err.Error()
	if strings.Contains(msg, "unknown field") {
		return ErrUnknownField
	}
	return ErrYAMLSyntax
}

var yamlPosRE = regexp.MustCompile(`\[(\d+):(\d+)\]`)

func extractYAMLPos(err error) (int, int) {
	if se, ok := err.(*yaml.SyntaxError); ok {
		if t := se.Token; t != nil && t.Position != nil {
			return t.Position.Line, t.Position.Column
		}
	}
	m := yamlPosRE.FindStringSubmatch(err.Error())
	if len(m) == 3 {
		var l, c int
		l, _ = strconv.Atoi(m[1]) // best-effort cleanup; the parse error already returned is what matters
		c, _ = strconv.Atoi(m[2]) // best-effort cleanup; the parse error already returned is what matters
		return l, c
	}
	return 0, 0
}

func cleanYAMLMessage(err error) string {
	s := err.Error()
	if i := strings.Index(s, "\n"); i > 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

// MemoryRootFromBytes extracts just `memory.root` from a stack manifest,
// ignoring everything else in it.
//
// It exists for the memory commands, which need only that one field and are
// advertised as hook- and CI-safe: a manifest that fails full validation —
// a bad `extends:` ref, say — must not make them fall back to a different
// store than the one the repo configured. Decoding is non-strict on
// purpose; this is a targeted read, not a validation pass.
//
// ok distinguishes the two ways of getting an empty root. True means the
// document decoded and simply has no `memory:` block, so the default root
// is correct. False means nothing could be read at all — the YAML itself is
// malformed — and the store's location is then genuinely unknown, which a
// caller must not paper over by guessing.
func MemoryRootFromBytes(raw []byte) (root string, ok bool) {
	var partial struct {
		Memory *MemoryConfig `yaml:"memory"`
	}
	if err := yaml.Unmarshal(raw, &partial); err != nil {
		return "", false
	}
	if partial.Memory == nil {
		return "", true
	}
	return partial.Memory.Root, true
}

// MemoryRootFromFile is MemoryRootFromBytes over a file on disk. An
// unreadable file reports ok=false.
func MemoryRootFromFile(filePath string) (root string, ok bool) {
	raw, err := os.ReadFile(filePath) // #nosec G304 -- reads the stack file at the path the invoker named
	if err != nil {
		return "", false
	}
	return MemoryRootFromBytes(raw)
}
