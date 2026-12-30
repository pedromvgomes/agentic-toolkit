package rulescontract

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/backlog"
)

// constants returns the values of the string constants of backlog's source
// that keep selects.
func constants(t *testing.T, keep func(name, typ string) bool) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "backlog", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, path := range files {
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			typ := ""
			if ident, ok := spec.Type.(*ast.Ident); ok {
				typ = ident.Name
			}
			for i, name := range spec.Names {
				if i >= len(spec.Values) || !keep(name.Name, typ) {
					continue
				}
				if lit, ok := spec.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					value, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatal(err)
					}
					out = append(out, value)
				}
			}
			return true
		})
	}
	slices.Sort(out)
	return out
}

func sorted[S ~string](in []S) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = string(v)
	}
	slices.Sort(out)
	return out
}

func labelNames() []string {
	var out []string
	for _, l := range backlog.Labels() {
		out = append(out, l.Name)
	}
	return out
}

func retiredNames() []string {
	var out []string
	for _, l := range backlog.Retired() {
		out = append(out, l.Name)
	}
	return out
}

func TestTheExportedListsHoldTheSourcesConstants(t *testing.T) {
	declared := constants(t, func(_, typ string) bool { return typ == "Reason" })
	if got := sorted(backlog.Reasons()); !slices.Equal(got, declared) {
		t.Errorf("Reasons() is %q, and the source declares %q", got, declared)
	}
	declared = constants(t, func(name, _ string) bool { return strings.HasPrefix(name, "Label") })
	if got := sorted(labelNames()); !slices.Equal(got, declared) {
		t.Errorf("Labels() is %q, and the source declares %q", got, declared)
	}
	// A retired label has no constant, and is never also a canonical one.
	for _, name := range retiredNames() {
		if slices.Contains(declared, name) {
			t.Errorf("%s is retired and canonical", name)
		}
	}
	for _, state := range append(backlog.StateLabels(), backlog.States()...) {
		if state != backlog.StateNone && !slices.Contains(declared, state) {
			t.Errorf("%s is a state and no label constant", state)
		}
	}
	for _, name := range constants(t, func(name, _ string) bool { return strings.HasPrefix(name, "State") }) {
		if !slices.Contains(backlog.States(), name) {
			t.Errorf("States() lacks %q", name)
		}
	}
}

func TestEveryReasonLabelAndStateHasACase(t *testing.T) {
	seen := map[string]map[string]bool{}
	mark := func(kind, value string) {
		if seen[kind] == nil {
			seen[kind] = map[string]bool{}
		}
		seen[kind][value] = true
	}
	decode := func(raw []byte, out any) {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
	}
	for _, c := range readCases(t, casesDir) {
		for _, s := range c.Steps {
			for _, x := range s.GitHub {
				for _, name := range carried(x.Body) {
					mark("label on an issue", name)
				}
			}
			if s.Expect.Result == nil {
				continue
			}
			switch s.Command {
			case "verify":
				var refused struct{ Reason string }
				decode(s.Expect.Result, &refused)
				mark("reason", refused.Reason)
			case "labels":
				var printed []struct{ Name string }
				decode(s.Expect.Result, &printed)
				for _, l := range printed {
					if s.Arguments.Retired {
						mark("retired label", l.Name)
					} else {
						mark("label", l.Name)
					}
				}
			case "list":
				var items []struct{ States []string }
				decode(s.Expect.Result, &items)
				for _, item := range items {
					for _, state := range item.States {
						mark("state label", state)
					}
				}
			case "state":
				mark("state", *s.Arguments.To)
			}
		}
	}
	for kind, values := range map[string][]string{
		"reason":            sorted(backlog.Reasons()),
		"label":             labelNames(),
		"label on an issue": labelNames(),
		"retired label":     retiredNames(),
		"state label":       backlog.StateLabels(),
		"state":             backlog.States(),
	} {
		for _, value := range values {
			if !seen[kind][value] {
				t.Errorf("no case for the %s %s", kind, value)
			}
		}
	}
}

// carried returns the names of the labels body, an issue or a list of them,
// reports on an issue.
func carried(body []byte) []string {
	type issue struct{ Labels []struct{ Name string } }
	var one issue
	var many []issue
	if json.Unmarshal(body, &one) == nil {
		many = []issue{one}
	} else if json.Unmarshal(body, &many) != nil {
		return nil
	}
	var out []string
	for _, i := range many {
		for _, l := range i.Labels {
			out = append(out, l.Name)
		}
	}
	return out
}
