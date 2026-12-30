package review

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
)

// ParseFile reads and decodes a review manifest from the local filesystem.
func ParseFile(filePath string) (*Manifest, error) {
	raw, err := os.ReadFile(filePath) // #nosec G304 -- parses the review manifest at the path the invoker named
	if err != nil {
		return nil, &ParseError{Path: filePath, Kind: ErrIO, Message: err.Error(), Wrapped: err}
	}
	return ParseBytes(filePath, raw)
}

// ParseBytes decodes raw YAML bytes into a Manifest and validates that it
// describes a review that could actually be staffed. filePath is used only in
// diagnostics.
//
// Decoding is strict: a key this build does not know is a hard error, not an
// ignored field. A manifest is read whole, and a typo silently dropped is a
// reviewer that never runs on a repo that believes it declared one.
func ParseBytes(filePath string, raw []byte) (*Manifest, error) {
	if err := refuseRetiredFields(filePath, raw); err != nil {
		return nil, err
	}
	var m Manifest
	dec := yaml.NewDecoder(bytes.NewReader(raw), yaml.Strict())
	if err := dec.Decode(&m); err != nil {
		line, col := extractYAMLPos(err)
		return nil, &ParseError{
			Path:    filePath,
			Line:    line,
			Column:  col,
			Kind:    classifyYAMLError(err),
			Message: cleanYAMLMessage(err),
			Wrapped: err,
		}
	}
	if err := m.validate(filePath); err != nil {
		return nil, err
	}
	return &m, nil
}

// refuseRetiredFields refuses a key the manifest does not read and names what
// replaces it, where the strict decode would only call the key unknown.
//
// A review's own rules are the Review notes in NotesDir, so `conventions:` is
// refused with that fix in the message. The strict decode alone would tell a
// repo setting it only that its manifest has a field this build does not
// know, and say nothing of where its rules belong.
func refuseRetiredFields(filePath string, raw []byte) error {
	var top map[string]interface{}
	if err := yaml.Unmarshal(raw, &top); err != nil {
		// The strict decode reports the syntax error with its position.
		return nil
	}
	if _, ok := top["conventions"]; ok {
		return fieldErr(filePath, "conventions", ErrRetiredField,
			"a review's own rules are Review notes: move each document into a note in %s/, "+
				"one Markdown file per note, naming the document under `include:` in its front matter",
			NotesDir)
	}
	return nil
}

// validate checks everything the type system and the strict decode cannot:
// that the names a manifest uses are names it declares, and that every rule
// could fire.
//
// Each check is a refusal rather than a warning. A panel naming a reviewer
// that does not exist cannot staff itself, and a rule pointing at a panel that
// does not exist can never raise anything — both leave a repo believing it has
// a review it does not have.
func (m *Manifest) validate(filePath string) error {
	if m.Version != SchemaVersion {
		return fieldErr(filePath, "version", ErrUnknownVersion,
			"manifest version %d is not %d, the only version this build reads", m.Version, SchemaVersion)
	}

	if len(m.Reviewers) == 0 {
		return fieldErr(filePath, "reviewers", ErrMissingRequired,
			"a manifest declares at least one reviewer")
	}
	for _, name := range sortedMapKeys(m.Reviewers) {
		runner := m.Reviewers[name]
		if err := runner.validate(filePath, "reviewers."+name); err != nil {
			return err
		}
		m.Reviewers[name] = runner
	}
	// Neither the judge nor the validator is required of the manifest. A panel
	// that resolves no judge reports its reviewers' findings as the review, and
	// whether a panel needs a validator depends on whether it validates, which
	// is checked per panel below.
	if m.Judge != nil {
		if err := m.Judge.validate(filePath, "judge"); err != nil {
			return err
		}
	}
	if m.Validator != nil {
		if err := m.Validator.validate(filePath, "validator"); err != nil {
			return err
		}
	}

	if len(m.Panels) == 0 {
		return fieldErr(filePath, "panels", ErrMissingRequired,
			"a manifest declares at least one panel")
	}
	for _, name := range sortedMapKeys(m.Panels) {
		panel := m.Panels[name]
		field := "panels." + name
		if len(panel.Reviewers) == 0 {
			return fieldErr(filePath, field+".reviewers", ErrMissingRequired,
				"a panel names at least one reviewer, or it cannot staff itself")
		}
		for i, reviewer := range panel.Reviewers {
			if _, ok := m.Reviewers[reviewer]; !ok {
				return fieldErr(filePath, fmt.Sprintf("%s.reviewers[%d]", field, i), ErrUnknownName,
					"%q is not a reviewer this manifest declares; declared: %s",
					reviewer, strings.Join(sortedMapKeys(m.Reviewers), ", "))
			}
		}
		// A solo name the panel does not list would be a reviewer the author
		// believes runs once and that does not run at all — or, misspelt, one
		// that silently runs at full quorum.
		for i, solo := range panel.Solo {
			if !slices.Contains(panel.Reviewers, solo) {
				return fieldErr(filePath, fmt.Sprintf("%s.solo[%d]", field, i), ErrUnknownName,
					"%q is not a reviewer this panel lists; listed: %s",
					solo, strings.Join(panel.Reviewers, ", "))
			}
		}
		if panel.Quorum < 0 {
			return fieldErr(filePath, field+".quorum", ErrInvalidPanel,
				"a quorum of %d runs nothing; omit it for one instance of each reviewer", panel.Quorum)
		}
		if panel.Judge != nil {
			if err := panel.Judge.validate(filePath, field+".judge"); err != nil {
				return err
			}
		}
		if panel.Validator != nil {
			if err := panel.Validator.validate(filePath, field+".validator"); err != nil {
				return err
			}
		}
		if panel.Validate != nil && *panel.Validate && m.EffectiveValidator(name) == nil {
			return fieldErr(filePath, field+".validate", ErrMissingRequired,
				"this panel validates, but neither it nor the manifest declares a validator")
		}
		if panel.Fallback != "" {
			if panel.Fallback == name {
				return fieldErr(filePath, field+".fallback", ErrInvalidPanel,
					"a panel cannot fall back to itself")
			}
			fallback, ok := m.Panels[panel.Fallback]
			if !ok {
				return fieldErr(filePath, field+".fallback", ErrUnknownName,
					"%q is not a panel this manifest declares; declared: %s",
					panel.Fallback, strings.Join(sortedMapKeys(m.Panels), ", "))
			}
			// A fallback cheaper than the panel it replaces would silently
			// give up whatever an escalation rule raised to this panel for:
			// the retry would run, answer, and look like the review the rule
			// asked for while spending a fraction of it. Equal cost is the
			// floor, not the ceiling — a panel may fall back to a deeper one.
			// Cost counts a solo reviewer once, so a fallback that moves a
			// reviewer into solo is shallower by exactly the runs it drops.
			if fallback.Cost() < panel.Cost() {
				return fieldErr(filePath, field+".fallback", ErrInvalidPanel,
					"%q costs less than this panel (%d run(s) vs %d); a fallback shallower than the panel it replaces would silently give up whatever escalation raised to it",
					panel.Fallback, fallback.Cost(), panel.Cost())
			}
			// A fallback is tried because a provider declined to serve the
			// credential; one that shares that provider would recur into the
			// identical block the moment it actually mattered, rather than
			// recovering from it.
			if shared := sharedProviders(m.Providers(name), m.Providers(panel.Fallback)); len(shared) > 0 {
				return fieldErr(filePath, field+".fallback", ErrInvalidPanel,
					"%q shares provider(s) %s with this panel; a block there would recur on the fallback instead of being recovered from",
					panel.Fallback, strings.Join(shared, ", "))
			}
		}
	}

	for _, ctx := range Contexts {
		name := m.Defaults.Default(ctx)
		field := "defaults." + string(ctx)
		if name == "" {
			return fieldErr(filePath, field, ErrMissingRequired,
				"every context names the panel it starts from")
		}
		if _, ok := m.Panels[name]; !ok {
			return fieldErr(filePath, field, ErrUnknownName,
				"%q is not a panel this manifest declares; declared: %s",
				name, strings.Join(sortedMapKeys(m.Panels), ", "))
		}
		// A context that posts validates every panel that does not opt out
		// with `validate: false`, so each of those needs a validator. A false
		// finding on a PR is published and blocks approval, rather than merely
		// cluttering a terminal.
		//
		// Every panel is checked, not the context's default alone: an
		// escalation raises to another panel and --panel names any of them, so
		// a panel that resolves no validator is a review that cannot post,
		// discovered when the rule that raised to it fires rather than now.
		if ctx.Posts() {
			for _, panelName := range sortedMapKeys(m.Panels) {
				if m.Panels[panelName].ValidatesIn(ctx) && m.EffectiveValidator(panelName) == nil {
					return fieldErr(filePath, "panels."+panelName+".validator", ErrMissingRequired,
						"the %s context posts, and a context that posts validates every panel that does not set validate: false, so panel %q needs a validator: declare one on the panel or on the manifest, or set validate: false on it",
						ctx, panelName)
				}
			}
		}
	}

	// An exclusion is checked for the two ways it goes silently wrong, which
	// are opposites: a pattern that can never match leaves a tree reviewed
	// that the repo believes is skipped, and one that matches everything
	// empties the review. Both are invisible in the output — a review of
	// nothing reports exactly what a clean review reports.
	for i, pattern := range m.Exclude {
		field := fmt.Sprintf("exclude[%d]", i)
		switch {
		case strings.TrimSpace(pattern) == "":
			return fieldErr(filePath, field, ErrMissingRequired,
				"an exclusion names a path glob; an empty one matches nothing and reads as a rule")
		case strings.HasSuffix(pattern, "/"):
			// The .gitignore habit. A trailing separator makes an empty final
			// segment, which no path segment equals, so the pattern matches
			// nothing at all — while reading exactly like the rule the author
			// meant to write.
			return fieldErr(filePath, field, ErrUnknownName,
				"%q ends in %q, which matches nothing: a path is a directory's contents, not the directory. Write %q to exclude the tree",
				pattern, "/", strings.TrimSuffix(pattern, "/")+"/**")
		case hasEmptySegment(pattern):
			// Covers a leading separator too: git names paths from the
			// repository root without one, so the pattern could never match.
			return fieldErr(filePath, field, ErrUnknownName,
				"%q has an empty path segment, so it would match nothing; paths are named from the repository root, separated by single slashes", pattern)
		case matchesEveryPath(pattern):
			// Excluding everything empties the review, and a review that found
			// nothing reads exactly like a review of nothing — which is what
			// unblocks approval.
			return fieldErr(filePath, field, ErrUnknownName,
				"%q excludes every file, which produces an empty review rather than a clean one; name the paths to skip", pattern)
		}
	}

	// A floor is refused rather than defaulted when it is not a rung. A word
	// off the ladder ranks below every severity, so an unchecked one would
	// oblige nothing and grant approval over every finding on the pull
	// request — silently, in the repo that took the trouble to set it.
	if floor := m.Approval.Floor; floor != "" && !floor.Valid() {
		return fieldErr(filePath, "approval.floor", ErrUnknownName,
			"%q is not a severity; use one of %s", floor, strings.Join(SeverityNames(), ", "))
	}

	for i, rule := range m.Escalate {
		field := fmt.Sprintf("escalate[%d]", i)
		if rule.To == "" {
			return fieldErr(filePath, field+".to", ErrMissingRequired,
				"an escalation names the panel it raises to")
		}
		if _, ok := m.Panels[rule.To]; !ok {
			return fieldErr(filePath, field+".to", ErrUnknownName,
				"%q is not a panel this manifest declares; declared: %s",
				rule.To, strings.Join(sortedMapKeys(m.Panels), ", "))
		}
		switch {
		case len(rule.All) > 0 && len(rule.Any) > 0:
			return fieldErr(filePath, field, ErrInvalidCondition,
				"a rule carries exactly one of `all:` or `any:`; this one carries both. Disjunction between two conjunctions is two rules")
		case len(rule.All) == 0 && len(rule.Any) == 0:
			return fieldErr(filePath, field, ErrMissingRequired,
				"a rule carries exactly one of `all:` or `any:`, with at least one condition under it")
		}
	}

	return nil
}

// validate checks one runner and parses its prompt reference.
func (r *Runner) validate(filePath, field string) error {
	if r.Provider == "" {
		return fieldErr(filePath, field+".provider", ErrMissingRequired,
			"a run names the coding-agent CLI it is driven through")
	}
	if r.Prompt.Raw == "" {
		return fieldErr(filePath, field+".prompt", ErrMissingRequired,
			"a run names the prompt body it is given")
	}
	parsed, err := ParsePromptRef(r.Prompt.Raw)
	if err != nil {
		return wrapFieldErr(filePath, field+".prompt", ErrInvalidPrompt, err)
	}
	r.Prompt = parsed
	return nil
}

// UnmarshalYAML stashes the verbatim string in Raw. The real parse runs during
// validation, so a diagnostic can name the field the reference came from
// rather than a line the strict decoder happened to be on.
func (p *PromptRef) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var s string
	if err := unmarshal(&s); err != nil {
		return fmt.Errorf("a prompt is a string, either `builtin:<name>` or `./<path>`: %w", err)
	}
	p.Raw = s
	return nil
}

// ParsePromptRef parses one `prompt:` value.
//
// Two forms and no third. A bare name would have to be resolved against
// something, and the only candidates are the builtin set and the repo — which
// is a lookup order that decides silently which body a reviewer got.
func ParsePromptRef(raw string) (PromptRef, error) {
	out := PromptRef{Raw: raw}
	switch {
	case raw == "":
		return PromptRef{}, fmt.Errorf("prompt is empty")

	case strings.HasPrefix(raw, builtinPrefix):
		name := strings.TrimPrefix(raw, builtinPrefix)
		if name == "" {
			return PromptRef{}, fmt.Errorf("%q names no builtin prompt", raw)
		}
		if !IsBuiltinPrompt(name) {
			return PromptRef{}, fmt.Errorf("%q is not a prompt that ships with agtk; the built-in ones are %s",
				name, strings.Join(BuiltinPrompts, ", "))
		}
		out.Kind = PromptBuiltin
		out.Name = name
		return out, nil

	case strings.HasPrefix(raw, "./"):
		// Cleaned and checked here rather than at read time: a path that
		// climbs out of the manifest's directory reaches code the branch
		// under review can write, which is the one place a reviewer's
		// instructions must never come from.
		cleaned := path.Clean(filepath.ToSlash(raw))
		if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || path.IsAbs(cleaned) {
			return PromptRef{}, fmt.Errorf("prompt path %q must stay inside %s", raw, ManifestDir)
		}
		out.Kind = PromptPath
		out.Path = cleaned
		return out, nil
	}
	return PromptRef{}, fmt.Errorf("prompt %q is neither `builtin:<name>` nor a path starting with `./`", raw)
}

// UnmarshalYAML decodes one `key: {operator: value}` clause.
//
// The one-key-per-level rule is enforced by counting rather than by the struct
// tags, because yaml.Strict() does not reach inside a mapping decoded
// dynamically — and counting is the stronger check anyway: it is what makes a
// two-key mapping an error instead of a silently inferred AND.
func (c *Condition) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var outer yaml.MapSlice
	if err := unmarshal(&outer); err != nil {
		return fmt.Errorf("a condition is one `key: {operator: value}` mapping: %w", err)
	}
	if len(outer) != 1 {
		if len(outer) == 0 {
			return fmt.Errorf("a condition is one `key: {operator: value}` mapping; this one is empty")
		}
		return fmt.Errorf("a condition is one `key: {operator: value}` mapping; this one has %d keys (%s). Two conditions in the rule's `all:` is the conjunction",
			len(outer), sortedKeys(mapSliceKeys(outer)))
	}

	name := fmt.Sprint(outer[0].Key)
	key := ConditionKey(name)
	if !key.Known() {
		return errUnknownKey(name)
	}

	inner, ok := outer[0].Value.(map[string]interface{})
	if !ok {
		return fmt.Errorf("%s takes `{operator: value}`, not a bare value; write one of %s — for example `%s: {%s: …}`",
			key, listOperators(key), key, key.Operators()[0])
	}
	if len(inner) != 1 {
		if len(inner) == 0 {
			return fmt.Errorf("%s takes exactly one operator; this one has none. Valid: %s", key, listOperators(key))
		}
		return fmt.Errorf("%s takes exactly one operator; this one has %d (%s). Two conditions in the rule's `all:` is the conjunction",
			key, len(inner), sortedKeys(mapKeys(inner)))
	}

	var opName string
	var value interface{}
	for k, v := range inner {
		opName, value = k, v
	}
	op := Operator(opName)
	if !key.Accepts(op) {
		return errWrongOperator(key, opName)
	}

	c.Raw = fmt.Sprintf("%s: {%s: …}", key, op)
	c.Key = key
	c.Operator = op

	switch conditionKeys[key].Operand {
	case operandGlobs:
		globs, err := decodeStrings(value)
		if err != nil {
			return fmt.Errorf("%s: %s takes globs: %w", key, op, err)
		}
		c.Globs = globs
		c.Raw = fmt.Sprintf("%s: {%s: [%s]}", key, op, strings.Join(globs, ", "))

	case operandSignals:
		names, err := decodeStrings(value)
		if err != nil {
			return fmt.Errorf("%s: %s takes signal names: %w", key, op, err)
		}
		for _, n := range names {
			sig := Signal(n)
			if !sig.Known() {
				return errUnknownSignal(n)
			}
			c.Signals = append(c.Signals, sig)
		}
		c.Raw = fmt.Sprintf("%s: {%s: [%s]}", key, op, strings.Join(names, ", "))

	case operandContexts:
		names, err := decodeStrings(value)
		if err != nil {
			return fmt.Errorf("%s: %s takes context names: %w", key, op, err)
		}
		for _, n := range names {
			ctx := Context(n)
			if !knownContext(ctx) {
				return errUnknownContext(n)
			}
			c.Contexts = append(c.Contexts, ctx)
		}
		c.Raw = fmt.Sprintf("%s: {%s: [%s]}", key, op, strings.Join(names, ", "))

	case operandInt:
		n, err := decodeInt(value)
		if err != nil {
			return fmt.Errorf("%s: %s takes a whole number: %w", key, op, err)
		}
		c.Number = n
		c.Raw = fmt.Sprintf("%s: {%s: %d}", key, op, n)
	}
	return nil
}

// decodeStrings reads an operator's value as a list of strings, accepting a
// single string as a one-member list.
//
// A list means "any of", which the operator's own name is what forces:
// `matches` over three globs holds when one matches, and conjunction over
// globs is two members of the rule's `all:`. Conjunction over a set has its
// own operator, `all_in`.
func decodeStrings(v interface{}) ([]string, error) {
	switch val := v.(type) {
	case string:
		if val == "" {
			return nil, fmt.Errorf("the value is empty")
		}
		return []string{val}, nil
	case []interface{}:
		if len(val) == 0 {
			return nil, fmt.Errorf("the list is empty, so the condition can never hold")
		}
		out := make([]string, 0, len(val))
		for _, item := range val {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("%v is not a string", item)
			}
			if s == "" {
				return nil, fmt.Errorf("the list has an empty member")
			}
			out = append(out, s)
		}
		return out, nil
	}
	return nil, fmt.Errorf("%v is neither a string nor a list of strings", v)
}

// decodeInt reads an operator's value as a count.
//
// Counts are never negative, and a rule comparing one against a negative
// number either always holds or never does — which is a rule that reads as a
// protection and is not one.
//
// The same is true of a number too large to hold. A value past the platform's
// int silently becomes a different number, and on a 32-bit build
// `changed_files: {gte: 4294967296}` would land on zero and make the rule fire
// on every change — so the range is checked before the conversion rather than
// the result inspected afterwards.
func decodeInt(v interface{}) (int, error) {
	var n int
	switch val := v.(type) {
	case int:
		n = val
	case int64:
		if val > math.MaxInt || val < math.MinInt {
			return 0, fmt.Errorf("%d is outside the range a count can take", val)
		}
		n = int(val)
	case uint64:
		if val > math.MaxInt {
			return 0, fmt.Errorf("%d is larger than any count a change can produce", val)
		}
		n = int(val)
	case uint:
		if val > math.MaxInt {
			return 0, fmt.Errorf("%d is larger than any count a change can produce", val)
		}
		n = int(val)
	default:
		return 0, fmt.Errorf("%v is not a whole number", v)
	}
	if n < 0 {
		return 0, fmt.Errorf("%d is negative, and a count never is", n)
	}
	return n, nil
}

// mapSliceKeys renders an ordered mapping's keys as strings.
func mapSliceKeys(m yaml.MapSlice) []string {
	out := make([]string, 0, len(m))
	for _, item := range m {
		out = append(out, fmt.Sprint(item.Key))
	}
	return out
}

// mapKeys renders a mapping's keys as strings.
func mapKeys(m map[string]interface{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// sortedMapKeys returns a map's keys in a stable order. Reviewer and panel
// names are identities and their declaration order carries no meaning, so
// every place that reads them sorts, and no diagnostic depends on which way
// the runtime happened to walk a map.
func sortedMapKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// sharedProviders names the providers two panels have in common, sorted.
func sharedProviders(a, b map[string]bool) []string {
	var out []string
	for p := range a {
		if b[p] {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// ===== YAML error helpers =====
//
// ErrUnknownField and the position both come from matching goccy's own error
// text, because the library reports neither through a typed error. A version
// bump that rewords the message degrades the kind to ErrYAMLSyntax and
// collapses the position to 0:0 without failing to compile, so both are worth
// re-checking deliberately after one.

func classifyYAMLError(err error) ErrorKind {
	if strings.Contains(err.Error(), "unknown field") {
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
	if m := yamlPosRE.FindStringSubmatch(err.Error()); len(m) == 3 {
		var l, c int
		l, _ = strconv.Atoi(m[1]) // #nosec G104 -- best-effort position; the parse error already returned is what matters
		c, _ = strconv.Atoi(m[2]) // #nosec G104 -- best-effort position; the parse error already returned is what matters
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
