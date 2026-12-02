package stack

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// ActionsKey is the key under which an entry's mapping form lists its
// actions: `{ref: <string>, <ActionsKey>: [<action>...]}`.
const ActionsKey = "actions"

// RefKey is the key holding the entry's reference in the mapping form.
const RefKey = "ref"

// EntryMapping documents the mapping form of a per-category entry. The parser
// decodes the mapping by hand, so that an unknown key or a malformed action
// is a typed error naming the entry; this struct exists so the schema
// document is generated from the same names the parser enforces.
type EntryMapping struct {
	Ref     string   `yaml:"ref"               agtkdoc:"required;The entry's reference, in any of the string forms: external URL, local path or bare name."`
	Actions []Action `yaml:"actions,omitempty" agtkdoc:"Steps run against the directory the entry renders to. Valid only for skills. Each is a mapping with exactly one key naming the action; the only action is copy."`
}

// Action is one step run against the directory an entry renders to. The
// set of actions is closed: exactly one field is set, and a key that names
// no known action is a parse error.
type Action struct {
	Copy *CopyAction `yaml:"copy,omitempty" agtkdoc:"Copies a file or directory tree from the repository the entry points at into the entry's rendered directory. Refuses to overwrite a file the skill ships or another action or entry owns."`
}

// CopyAction copies a file or directory tree from the repository the entry
// points at into the entry's rendered directory.
//
// From is relative to $SOURCE — the root of that repository at its pinned
// commit — and To is relative to $TARGET, the rendered directory of the
// entry on each platform. Both are clean, forward-slash paths that stay
// inside their root; agtk expands the two roots itself and reads nothing
// from the environment.
type CopyAction struct {
	From string `yaml:"from" agtkdoc:"required;Source path: $SOURCE/PATH, where $SOURCE is the root of the repository the entry points at, at its locked commit (for a local entry, the repository holding the stack). No other variable is allowed and agtk expands this one itself; '..' and absolute paths are refused."`
	To   string `yaml:"to"   agtkdoc:"required;Destination path: $TARGET/PATH, where $TARGET is the entry's rendered directory on each platform (.claude/skills/NAME/ on Claude, .agents/skills/NAME/ on Codex). Same path rules as from."`
}

const (
	sourceRoot = "SOURCE"
	targetRoot = "TARGET"
)

type shapeError struct{ msg string }

func (e *shapeError) Error() string { return e.msg }

func shapeErrorf(format string, args ...any) *shapeError {
	return &shapeError{msg: fmt.Sprintf(format, args...)}
}

// entryFromDecoded builds an EntryRef from what the YAML decoder produced
// for one list element: a string, or a mapping with `ref` and an optional
// action list. A malformed mapping is recorded on the result rather than
// returned, so ParseBytes can report it with a typed kind.
func entryFromDecoded(v any) (EntryRef, error) {
	switch t := v.(type) {
	case string:
		return EntryRef{Raw: t}, nil
	case map[string]any:
		return entryFromMapping(t), nil
	}
	return EntryRef{}, fmt.Errorf("entry must be a string or a mapping with %q and %q", RefKey, ActionsKey)
}

func entryFromMapping(m map[string]any) EntryRef {
	var out EntryRef
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k != RefKey && k != ActionsKey {
			out.shapeErr = shapeErrorf("unknown field %q in entry (allowed: %s, %s)", k, RefKey, ActionsKey)
			return out
		}
	}
	ref, ok := m[RefKey]
	if !ok {
		out.shapeErr = shapeErrorf("entry mapping is missing %q", RefKey)
		return out
	}
	refStr, ok := ref.(string)
	if !ok {
		out.shapeErr = shapeErrorf("%q must be a string", RefKey)
		return out
	}
	out.Raw = refStr

	raw, present := m[ActionsKey]
	if !present {
		return out
	}
	list, ok := raw.([]any)
	if !ok {
		out.shapeErr = shapeErrorf("%q must be a list of actions", ActionsKey)
		return out
	}
	for i, item := range list {
		a, err := parseAction(item)
		if err != nil {
			out.shapeErr = shapeErrorf("%s[%d]: %v", ActionsKey, i, err)
			return out
		}
		out.Actions = append(out.Actions, a)
	}
	return out
}

func parseAction(v any) (Action, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return Action{}, fmt.Errorf("an action must be a mapping like {copy: {from: ..., to: ...}}")
	}
	if len(m) != 1 {
		return Action{}, fmt.Errorf("an action must have exactly one key (known actions: copy)")
	}
	for key, body := range m {
		if key != "copy" {
			return Action{}, fmt.Errorf("unknown action %q (known actions: copy)", key)
		}
		c, err := parseCopy(body)
		if err != nil {
			return Action{}, fmt.Errorf("copy: %v", err)
		}
		return Action{Copy: &c}, nil
	}
	return Action{}, nil
}

func parseCopy(v any) (CopyAction, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return CopyAction{}, fmt.Errorf("must be a mapping with from and to")
	}
	for k := range m {
		if k != "from" && k != "to" {
			return CopyAction{}, fmt.Errorf("unknown field %q (allowed: from, to)", k)
		}
	}
	fromRaw, ok := m["from"]
	if !ok {
		return CopyAction{}, fmt.Errorf("missing from")
	}
	toRaw, ok := m["to"]
	if !ok {
		return CopyAction{}, fmt.Errorf("missing to")
	}
	fromStr, ok := fromRaw.(string)
	if !ok {
		return CopyAction{}, fmt.Errorf("from must be a string")
	}
	toStr, ok := toRaw.(string)
	if !ok {
		return CopyAction{}, fmt.Errorf("to must be a string")
	}
	from, err := expandRooted(fromStr, sourceRoot)
	if err != nil {
		return CopyAction{}, fmt.Errorf("from: %v", err)
	}
	to, err := expandRooted(toStr, targetRoot)
	if err != nil {
		return CopyAction{}, fmt.Errorf("to: %v", err)
	}
	return CopyAction{From: from, To: to}, nil
}

// expandRooted checks that s is `$ROOT/<rel>` or `${ROOT}/<rel>` and returns
// the cleaned relative path. Any other variable, an absolute or `..`
// path, and a path that cleans to the root itself are refused.
func expandRooted(s, root string) (string, error) {
	var rest string
	switch {
	case strings.HasPrefix(s, "$"+root+"/"):
		rest = s[len(root)+2:]
	case strings.HasPrefix(s, "${"+root+"}/"):
		rest = s[len(root)+4:]
	default:
		return "", fmt.Errorf("%q must start with $%s/ (or ${%s}/)", s, root, root) // [lydite:exclude_from_mutation][replace-return: the string returned beside a non-nil error is discarded by every caller, so no test can observe it]
	}
	if strings.Contains(rest, "$") {
		return "", fmt.Errorf("%q contains a variable; only the leading $%s is expanded", s, root) // [lydite:exclude_from_mutation][replace-return: the string returned beside a non-nil error is discarded by every caller, so no test can observe it]
	}
	if strings.Contains(rest, `\`) {
		return "", fmt.Errorf("%q must use forward slashes", s)
	}
	if rest == "" || strings.HasPrefix(rest, "/") {
		return "", fmt.Errorf("%q must name a relative path after $%s/", s, root) // [lydite:exclude_from_mutation][replace-return: the string returned beside a non-nil error is discarded by every caller, so no test can observe it]
	}
	for _, seg := range strings.Split(rest, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%q must not contain '..'", s) // [lydite:exclude_from_mutation][replace-return: the string returned beside a non-nil error is discarded by every caller, so no test can observe it]
		}
	}
	clean := path.Clean(rest)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) {
		return "", fmt.Errorf("%q does not stay inside $%s", s, root) // [lydite:exclude_from_mutation][replace-return: the string returned beside a non-nil error is discarded by every caller, so no test can observe it]
	}
	return clean, nil
}
