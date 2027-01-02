package definitions

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
)

// ParseInCatalog parses one entry-point file at fsPath inside a source
// filesystem. fsPath is forward-slash, relative to the source root, and
// must be of the form "<DefinitionsDir>/<category>/...". Category and the
// canonical name are derived from fsPath.
func ParseInCatalog(fsys fs.FS, fsPath string) (Definition, error) {
	fsPath = path.Clean(filepath.ToSlash(fsPath))
	rel, ok := strings.CutPrefix(fsPath, DefinitionsDir+"/")
	parts := strings.Split(rel, "/")
	if !ok || len(parts) < 2 {
		return nil, newErr(fsPath, ErrUnknownCategory,
			"expected %s/<category>/...", DefinitionsDir)
	}
	cat := CategoryFromDir(parts[0])
	if cat == "" {
		return nil, newErr(fsPath, ErrUnknownCategory,
			"unknown category directory %q", parts[0])
	}
	relWithinCat := strings.Join(parts[1:], "/")
	raw, err := fs.ReadFile(fsys, fsPath)
	if err != nil {
		return nil, &ParseError{Path: fsPath, Kind: ErrIO, Message: err.Error(), Wrapped: err}
	}
	derivedName, err := deriveName(cat, fsPath, relWithinCat)
	if err != nil {
		return nil, err
	}
	return parseBytes(fsPath, cat, derivedName, raw, true)
}

// ParseBundle parses a folder-shaped definition where fsys is rooted at
// the bundle directory itself — the parent folder containing the entry-
// point file (SKILL.md or AGENT.md) plus any bundled resources. name is
// the canonical name to validate the entry's frontmatter `name:` field
// against; it is typically derived from the URL last segment by callers
// resolving an external preset ref.
//
// Only the bundle-shaped categories (skill, agent) are supported. Other
// categories return an ErrUnknownCategory error.
func ParseBundle(fsys fs.FS, cat Category, name string) (Definition, error) {
	var entry string
	switch cat {
	case CategorySkill:
		entry = "SKILL.md"
	case CategoryAgent:
		entry = "AGENT.md"
	default:
		return nil, newErr(name, ErrUnknownCategory,
			"ParseBundle: only skill and agent are bundle-shaped (got %q)", cat)
	}
	raw, err := fs.ReadFile(fsys, entry)
	if err != nil {
		return nil, &ParseError{Path: entry, Kind: ErrIO, Message: err.Error(), Wrapped: err}
	}
	return parseBytes(entry, cat, name, raw, true)
}

// modelledSkillKeys are the top-level frontmatter keys a Skill models. In a
// lenient parse every other key is foreign. `requires` is deliberately not
// among them: a third party's `requires:` is its own field, not a list of
// `category/name` definitions.
var modelledSkillKeys = map[string]bool{
	"name":        true,
	"description": true,
	"platforms":   true,
	"tags":        true,
	"extensions":  true,
}

// ParseForeignSkill parses a skill bundle imported from a third party's
// repository, rooted at the bundle directory like ParseBundle.
//
// The modelled fields are validated exactly as ParseBundle validates them.
// Every other top-level frontmatter key is kept in Skill.Foreign with its
// value intact, `requires` included, so it is never resolved as a
// definition reference. The declared `name:` is the skill's name rather
// than something that must equal dirName: the third party chose its
// directory and its name independently, and the rendered directory is keyed
// by the name.
func ParseForeignSkill(fsys fs.FS, dirName string) (Definition, error) {
	const entry = "SKILL.md"
	raw, err := fs.ReadFile(fsys, entry)
	if err != nil {
		return nil, &ParseError{Path: entry, Kind: ErrIO, Message: err.Error(), Wrapped: err}
	}
	fm, body, err := splitFrontmatter(entry, raw)
	if err != nil {
		return nil, err
	}

	var all yaml.MapSlice
	if len(bytes.TrimSpace(fm)) > 0 {
		dec := yaml.NewDecoder(bytes.NewReader(fm), yaml.UseOrderedMap())
		if err := dec.Decode(&all); err != nil {
			line, col := extractYAMLPos(err)
			return nil, &ParseError{Path: entry, Line: line, Column: col, Kind: ErrYAMLSyntax, Message: cleanYAMLMessage(err), Wrapped: err}
		}
	}

	var modelled, foreign yaml.MapSlice
	for _, item := range all {
		key, _ := item.Key.(string)
		if modelledSkillKeys[key] {
			modelled = append(modelled, item)
		} else {
			foreign = append(foreign, item)
		}
	}

	s := &Skill{}
	if len(modelled) > 0 { // [lydite:exclude_from_mutation][conditional-boundary ">" -> ">=": with no modelled key the re-read decodes an empty mapping into the zero Skill, the same value the guard leaves]
		mb, err := yaml.Marshal(modelled)
		if err != nil {
			return nil, newErr(entry, ErrYAMLSyntax, "re-reading modelled frontmatter: %v", err)
		}
		if err := strictDecode(entry, mb, s); err != nil {
			return nil, err
		}
	}
	s.Body = string(body)
	s.Foreign = foreign

	if err := validateCommon(entry, s, dirName, false); err != nil {
		return nil, err
	}
	if err := s.validate(entry); err != nil {
		return nil, err
	}
	return s, nil
}

// ParseFile parses one file-shaped definition. fsys is rooted at the
// file's parent directory and filename is the entry-point file's basename
// (e.g. "style.md", "transport.yaml"). Layout-agnostic: nothing about
// path prefixes or wrapping directories is enforced.
//
// The canonical name comes from the file's top-level `name:` field. If
// absent, it falls back to the filename stem (extension stripped).
// Per-category nesting rules apply: rule, instruction, hook, mcp,
// setting, workflow and review-note must have flat names; command may
// contain '/'.
// A workflow's name is always its `id` field; a file without one is
// rejected rather than named after its stem.
//
// Only file-shaped categories are supported. Skill/agent return
// ErrUnknownCategory — use ParseBundle.
func ParseFile(fsys fs.FS, cat Category, filename string) (Definition, error) {
	switch cat {
	case CategoryRule, CategoryInstruction, CategoryCommand, CategoryHook, CategoryMCP, CategorySetting, CategoryWorkflow, CategoryReviewNote:
		// ok
	default:
		return nil, newErr(filename, ErrUnknownCategory,
			"ParseFile: only file-shaped categories are supported (got %q)", cat)
	}
	raw, err := fs.ReadFile(fsys, filename)
	if err != nil {
		return nil, &ParseError{Path: filename, Kind: ErrIO, Message: err.Error(), Wrapped: err}
	}
	fallback := stripExt(filename)
	return parseBytes(filename, cat, fallback, raw, false)
}

// parseBytes is the shared core: classify file shape, run the decode, run
// validation, attach the body for prose categories.
//
// strictName=true (ParseInCatalog, ParseBundle): the file's `name:` field,
// if set, must equal derivedName.
// strictName=false (ParseFile): the file's `name:` field wins;
// derivedName is used only as a fallback when the file omits `name:`.
func parseBytes(path string, cat Category, derivedName string, raw []byte, strictName bool) (Definition, error) {
	if cat == CategoryWorkflow {
		return parseWorkflow(path, derivedName, raw, strictName)
	}
	def := newDef(cat)
	if def == nil {
		return nil, newErr(path, ErrUnknownCategory, "no struct registered for category %q", cat)
	}

	var (
		yamlBytes []byte
		body      []byte
	)

	if isMarkdownCategory(cat) {
		fm, b, err := splitFrontmatter(path, raw)
		switch {
		case err == nil:
			yamlBytes = fm
			body = b
		case frontmatterOptional(cat) && IsKind(err, ErrFrontmatterMissing):
			// Bare-markdown form: no frontmatter at all. Treat the whole
			// file as the body; Common fields (description, name) get
			// their zero values and Common-level validation tolerates
			// the empty description for this category.
			yamlBytes = nil
			body = raw
		default:
			return nil, err
		}
	} else {
		yamlBytes = raw
	}

	if len(yamlBytes) > 0 {
		if err := strictDecode(path, yamlBytes, def); err != nil {
			return nil, err
		}
	}

	if isMarkdownCategory(cat) {
		setBody(def, string(body))
	}

	if err := validateCommon(path, def, derivedName, strictName); err != nil {
		return nil, err
	}
	if err := def.validate(path); err != nil {
		return nil, err
	}
	return def, nil
}

// newDef returns a freshly-allocated struct pointer for cat.
func newDef(cat Category) Definition {
	switch cat {
	case CategorySkill:
		return &Skill{}
	case CategoryRule:
		return &Rule{}
	case CategoryInstruction:
		return &Instruction{}
	case CategoryAgent:
		return &Agent{}
	case CategoryCommand:
		return &Command{}
	case CategoryHook:
		return &Hook{}
	case CategoryMCP:
		return &MCPServer{}
	case CategorySetting:
		return &Setting{}
	case CategoryWorkflow:
		return &Workflow{}
	case CategoryReviewNote:
		return &ReviewNote{}
	}
	return nil
}

func isMarkdownCategory(cat Category) bool {
	switch cat {
	case CategorySkill, CategoryRule, CategoryInstruction, CategoryAgent, CategoryCommand, CategoryReviewNote:
		return true
	}
	return false
}

// descriptionOptional reports whether the Common.Description field may
// be empty for a category. Rules may omit it because their frontmatter
// is optional; a workflow takes it from hatua's display title, which
// hatua's own validation requires, so a missing one is reported as
// hatua's refusal rather than as a missing description. A review note has
// no description key at all: its front matter is a repo note's.
func descriptionOptional(cat Category) bool {
	return cat == CategoryRule || cat == CategoryWorkflow || cat == CategoryReviewNote
}

// frontmatterOptional reports whether a markdown category accepts files
// with no leading `---` block (whole file = body, no metadata).
//
// Rules opt in: a Claude rule is just plain markdown that CLAUDE.md
// aggregates, so requiring frontmatter would force users to invent
// metadata that no adapter actually consumes. Review notes opt in for the
// reason a repo's own notes do: a note without front matter applies to
// every review and includes nothing. Skills, agents,
// instructions, and commands all carry adapter-relevant metadata
// (description used for routing/discovery, tools list, argument hints,
// platforms allowlists), so they keep the strict requirement.
//
// When/if the Cursor adapter ships, it can synthesize the metadata it
// needs (description/globs/alwaysApply) from defaults rather than
// pushing the requirement onto every consumer up front.
func frontmatterOptional(cat Category) bool {
	return cat == CategoryRule || cat == CategoryReviewNote
}

// setBody assigns the markdown body to definitions that carry one.
func setBody(def Definition, body string) {
	switch d := def.(type) {
	case *Skill:
		d.Body = body
	case *Rule:
		d.Body = body
	case *Instruction:
		d.Body = body
	case *Agent:
		d.Body = body
	case *Command:
		d.Body = body
	case *ReviewNote:
		d.Body = body
	}
}

// parseWorkflow reads a Workflow Definition. The decode is lenient: the
// document is hatua's format, so a strict decode against Workflow's two
// fields would reject every valid one, and its full shape is hatua's to
// validate. The `id` is required and is the canonical name — under
// strictName it must equal derivedName, and otherwise derivedName plays
// no part.
func parseWorkflow(path, derivedName string, raw []byte, strictName bool) (Definition, error) {
	w := &Workflow{Source: raw}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := yaml.Unmarshal(raw, w); err != nil {
			line, col := extractYAMLPos(err)
			return nil, &ParseError{
				Path:    path,
				Line:    line,
				Column:  col,
				Kind:    ErrYAMLSyntax,
				Message: cleanYAMLMessage(err),
				Wrapped: err,
			}
		}
	}
	if w.ID == "" {
		return nil, newErr(path, ErrMissingRequired, "id is required")
	}
	if strictName && w.ID != derivedName {
		return nil, newErr(path, ErrInvalidName,
			"id %q does not match path-derived name %q", w.ID, derivedName)
	}
	w.Name = w.ID
	w.Description = w.Title
	if err := validateCommon(path, w, derivedName, strictName); err != nil {
		return nil, err
	}
	if err := w.validate(path); err != nil {
		return nil, err
	}
	return w, nil
}

// ===== frontmatter =====

var (
	frontmatterOpen  = regexp.MustCompile(`^---[[:space:]]*\r?\n`)
	frontmatterClose = regexp.MustCompile(`(?m)^---(?:[[:space:]]*\r?\n|[ \t]*\z)`)
)

func splitFrontmatter(path string, raw []byte) (yaml, body []byte, err error) {
	// Only the closing delimiter can end the file without a newline.
	first := frontmatterOpen.FindIndex(raw)
	if first == nil {
		return nil, nil, newErr(path, ErrFrontmatterMissing,
			"file must begin with a YAML frontmatter block delimited by ---")
	}
	rest := raw[first[1]:]
	close := frontmatterClose.FindIndex(rest)
	if close == nil {
		return nil, nil, newErr(path, ErrFrontmatterUnclosed,
			"frontmatter opening --- is not followed by a closing ---")
	}
	yaml = rest[:close[0]]
	body = rest[close[1]:]
	return yaml, body, nil
}

// ===== strict YAML decode =====

func strictDecode(path string, src []byte, into interface{}) error {
	dec := yaml.NewDecoder(bytes.NewReader(src), yaml.Strict())
	if err := dec.Decode(into); err != nil {
		line, col := extractYAMLPos(err)
		kind := classifyYAMLError(err)
		return &ParseError{
			Path:    path,
			Line:    line,
			Column:  col,
			Kind:    kind,
			Message: cleanYAMLMessage(err),
			Wrapped: err,
		}
	}
	return nil
}

// classifyYAMLError maps goccy/go-yaml errors to our error kinds.
// Strict mode emits unknown-field errors with a recognizable message.
func classifyYAMLError(err error) ErrorKind {
	msg := err.Error()
	if strings.Contains(msg, "unknown field") {
		return ErrUnknownField
	}
	return ErrYAMLSyntax
}

// extractYAMLPos pulls a line/column from goccy errors when present. The
// library's syntax errors expose Token().Position; we read from the message
// as a fallback to avoid taking a hard dependency on internal types.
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

// cleanYAMLMessage strips repeated source-context dumps that goccy adds so
// the ParseError message stays readable. The Wrapped error keeps the full
// original.
func cleanYAMLMessage(err error) string {
	s := err.Error()
	if i := strings.Index(s, "\n"); i > 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

// ===== name derivation =====

// deriveName computes the canonical name from a category-relative path.
// Callers must pass a non-empty relWithinCat (the segment of the file path
// that follows .agentic-toolkit/catalog/<category>/).
func deriveName(cat Category, path, relWithinCat string) (string, error) {
	switch cat {
	case CategorySkill:
		// <name>/SKILL.md
		parts := strings.Split(relWithinCat, "/")
		if len(parts) != 2 || strings.ToUpper(parts[1]) != "SKILL.MD" {
			return "", newErr(path, ErrInvalidName,
				"skills must live at <name>/SKILL.md (got %q)", relWithinCat)
		}
		return parts[0], nil
	case CategoryAgent:
		// <name>/AGENT.md
		parts := strings.Split(relWithinCat, "/")
		if len(parts) != 2 || strings.ToUpper(parts[1]) != "AGENT.MD" {
			return "", newErr(path, ErrInvalidName,
				"agents must live at <name>/AGENT.md (got %q)", relWithinCat)
		}
		return parts[0], nil
	case CategoryRule, CategoryInstruction, CategoryHook, CategoryMCP, CategorySetting, CategoryWorkflow, CategoryReviewNote:
		if strings.Contains(relWithinCat, "/") {
			return "", newErr(path, ErrInvalidName,
				"%s definitions must be flat (got nested path %q)", cat, relWithinCat)
		}
		return stripExt(relWithinCat), nil
	case CategoryCommand:
		// nesting allowed — full path under commands/, joined with /
		return stripExt(relWithinCat), nil
	}
	return "", newErr(path, ErrUnknownCategory, "category %q not supported", cat)
}

func stripExt(name string) string {
	ext := filepath.Ext(name)
	return strings.TrimSuffix(name, ext)
}

// validateNameForCategory enforces per-category name shape on the
// already-resolved canonical name. For ParseInCatalog these checks are
// redundant with deriveName's path-based logic but harmless; for
// ParseFile (where the name comes from frontmatter or filename stem)
// this is the gate.
func validateNameForCategory(path string, cat Category, name string) error {
	if name == "" {
		return newErr(path, ErrInvalidName, "name is empty")
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") {
		return newErr(path, ErrInvalidName,
			"name %q must not start or end with '/'", name)
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return newErr(path, ErrInvalidName,
				"name %q contains invalid segment %q", name, seg)
		}
	}
	if cat != CategoryCommand && strings.Contains(name, "/") {
		return newErr(path, ErrInvalidName,
			"%s names must be flat (got %q)", cat, name)
	}
	return nil
}

// ===== Common-level validation =====

func validateCommon(path string, def Definition, derivedName string, strictName bool) error {
	c := def.GetCommon()

	if c.Description == "" && !descriptionOptional(def.Category()) {
		return newErr(path, ErrMissingRequired, "description is required")
	}

	if c.Name == "" {
		c.Name = derivedName
	} else if strictName && c.Name != derivedName {
		return newErr(path, ErrInvalidName,
			"name %q does not match path-derived name %q", c.Name, derivedName)
	}

	if err := validateNameForCategory(path, def.Category(), c.Name); err != nil {
		return err
	}

	for _, p := range c.Platforms {
		if !IsKnownPlatform(p) {
			return newErr(path, ErrUnknownPlatform,
				"unknown platform %q (known: %v)", p, AllPlatforms)
		}
	}

	if len(c.Platforms) > 0 {
		if err := validateExtensionsAgainstPlatforms(path, def); err != nil {
			return err
		}
	}
	return nil
}

// validateExtensionsAgainstPlatforms enforces the rule that when platforms
// is set explicitly, populated extension blocks must reference a listed
// platform.
func validateExtensionsAgainstPlatforms(path string, def Definition) error {
	listed := map[Platform]bool{}
	for _, p := range def.GetCommon().Platforms {
		listed[p] = true
	}
	for plat, present := range presentExtensions(def) {
		if present && !listed[plat] {
			return newErr(path, ErrPlatformExtension,
				"extensions.%s is set but platforms list (%v) does not include %s — add %s to platforms or drop the extension",
				plat, def.GetCommon().Platforms, plat, plat)
		}
	}
	return nil
}

// presentExtensions returns a map[platform]isPopulated for each category's
// extension struct. Done by switch rather than reflection to keep the
// schema definition (struct shape) the only source of truth.
func presentExtensions(def Definition) map[Platform]bool {
	m := map[Platform]bool{}
	switch d := def.(type) {
	case *Skill:
		m[PlatformClaude] = d.Extensions.Claude != nil
	case *Rule:
		m[PlatformCursor] = d.Extensions.Cursor != nil
	case *Agent:
		m[PlatformClaude] = d.Extensions.Claude != nil
		m[PlatformCursor] = d.Extensions.Cursor != nil
		m[PlatformOpenCode] = d.Extensions.OpenCode != nil
		m[PlatformCodex] = d.Extensions.Codex != nil
	case *Command:
		m[PlatformOpenCode] = d.Extensions.OpenCode != nil
		m[PlatformCopilot] = d.Extensions.Copilot != nil
	case *Hook:
		m[PlatformClaude] = d.Extensions.Claude != nil
		m[PlatformCursor] = d.Extensions.Cursor != nil
		m[PlatformCodex] = d.Extensions.Codex != nil
	case *MCPServer:
		m[PlatformClaude] = d.Extensions.Claude != nil
		m[PlatformOpenCode] = d.Extensions.OpenCode != nil
		m[PlatformCodex] = d.Extensions.Codex != nil
	}
	return m
}

// ===== category-specific validate methods =====

func (s *Skill) validate(path string) error { return nil }

func (r *Rule) validate(path string) error { return nil }

func (i *Instruction) validate(path string) error { return nil }

func (a *Agent) validate(path string) error {
	if a.Color != "" {
		ok := false
		for _, c := range AllAgentColors {
			if c == a.Color {
				ok = true
				break
			}
		}
		if !ok {
			return newErr(path, ErrUnknownColor,
				"color %q is not one of %v", a.Color, AllAgentColors)
		}
	}
	return nil
}

func (c *Command) validate(path string) error { return nil }

func (h *Hook) validate(path string) error {
	if h.Event == "" {
		return newErr(path, ErrMissingRequired, "event is required")
	}
	if h.Handler.Type == "" {
		return newErr(path, ErrMissingRequired, "handler.type is required")
	}
	ok := false
	for _, t := range AllHandlerTypes {
		if t == h.Handler.Type {
			ok = true
			break
		}
	}
	if !ok {
		return newErr(path, ErrUnknownHandler,
			"handler.type %q is not one of %v", h.Handler.Type, AllHandlerTypes)
	}
	switch h.Handler.Type {
	case HandlerCommand:
		if h.Handler.Command == "" {
			return newErr(path, ErrHandlerShape,
				"handler.command is required when handler.type is %q", HandlerCommand)
		}
		if h.Handler.Prompt != "" {
			return newErr(path, ErrHandlerShape,
				"handler.prompt must be empty when handler.type is %q", HandlerCommand)
		}
	case HandlerPrompt:
		if h.Handler.Prompt == "" {
			return newErr(path, ErrHandlerShape,
				"handler.prompt is required when handler.type is %q", HandlerPrompt)
		}
		if h.Handler.Command != "" {
			return newErr(path, ErrHandlerShape,
				"handler.command must be empty when handler.type is %q", HandlerPrompt)
		}
	}
	return nil
}

func (m *MCPServer) validate(path string) error {
	if m.Transport == "" {
		return newErr(path, ErrMissingRequired, "transport is required")
	}
	ok := false
	for _, t := range AllTransports {
		if t == m.Transport {
			ok = true
			break
		}
	}
	if !ok {
		return newErr(path, ErrUnknownTransport,
			"transport %q is not one of %v", m.Transport, AllTransports)
	}
	switch m.Transport {
	case TransportStdio:
		if m.Command == "" {
			return newErr(path, ErrMissingRequired,
				"command is required when transport is %q", TransportStdio)
		}
		if m.URL != "" || len(m.Headers) > 0 || m.OAuth != nil {
			return newErr(path, ErrTransportConflict,
				"http/sse fields (url, headers, oauth) are not allowed when transport is %q", TransportStdio)
		}
	case TransportHTTP, TransportSSE:
		if m.URL == "" {
			return newErr(path, ErrMissingRequired,
				"url is required when transport is %q", m.Transport)
		}
		if m.Command != "" || len(m.Args) > 0 || len(m.Env) > 0 {
			return newErr(path, ErrTransportConflict,
				"stdio fields (command, args, env) are not allowed when transport is %q", m.Transport)
		}
	}
	return nil
}

func (w *Workflow) validate(path string) error {
	doc, err := ValidateWorkflowSource(path, w.Source)
	if err != nil {
		return err
	}
	w.Document = doc
	return nil
}

func (n *ReviewNote) validate(path string) error {
	for _, inc := range n.Include {
		if _, _, err := ParseReviewNoteInclude(inc); err != nil {
			return newErr(path, ErrReviewNoteInclude, "include %q: %v", inc, err)
		}
	}
	return nil
}

// ErrReviewNoteInclude is a review note's `include:` entry that names no
// definition a note can include.
const ErrReviewNoteInclude ErrorKind = "review_note_include"

// ParseReviewNoteInclude reads one entry of a review note's `include:` as
// the category and name of the definition it names. Only an instruction or a
// rule can be included, written `instructions/<name>` or `rules/<name>`:
// those are the categories whose whole content is prose a reviewer can hold a
// change to, and naming one by category and name rather than by path is what
// keeps the include inside the stack that lists the note.
func ParseReviewNoteInclude(inc string) (Category, string, error) {
	dir, name, ok := strings.Cut(inc, "/")
	if !ok || name == "" {
		return "", "", fmt.Errorf("an include is instructions/<name> or rules/<name>")
	}
	var cat Category
	switch dir {
	case CategoryInstruction.CategoryDir():
		cat = CategoryInstruction
	case CategoryRule.CategoryDir():
		cat = CategoryRule
	default:
		return "", "", fmt.Errorf("an include names an instruction or a rule, as instructions/<name> or rules/<name>, not %q", dir)
	}
	if err := validateNameForCategory(inc, cat, name); err != nil {
		var pe *ParseError
		if errors.As(err, &pe) {
			return "", "", errors.New(pe.Message)
		}
		return "", "", err
	}
	return cat, name, nil
}

func (s *Setting) validate(path string) error {
	if len(s.Value) == 0 {
		return newErr(path, ErrMissingRequired,
			"value is required and must contain at least one top-level key")
	}
	return nil
}
