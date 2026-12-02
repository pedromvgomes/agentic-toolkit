package tests

import (
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

func parseStack(t *testing.T, body string) (*stack.Stack, error) {
	t.Helper()
	return stack.ParseBytes("s.yaml", []byte(body))
}

func TestAPlainStringEntryHasNoActions(t *testing.T) {
	s, err := parseStack(t, "skills:\n  - plain\n")
	if err != nil {
		t.Fatal(err)
	}
	if s.Skills[0].Kind != stack.RefBare || s.Skills[0].Name != "plain" || len(s.Skills[0].Actions) != 0 {
		t.Errorf("entry = %+v", s.Skills[0])
	}
}

func TestAMappingEntryCarriesItsRefAndActions(t *testing.T) {
	want := []stack.Action{
		{Copy: &stack.CopyAction{From: "shared", To: "shared"}},
		{Copy: &stack.CopyAction{From: "policies/x", To: "p/x"}},
	}
	styles := map[string]string{
		"block": `skills:
  - ref: github.com/o/r.git/skills/s@v1
    ` + stack.ActionsKey + `:
      - copy:
          from: $SOURCE/shared
          to: $TARGET/shared
      - copy:
          from: ${SOURCE}/policies/x
          to: ${TARGET}/p/x
`,
		"flow": `skills:
  - { ref: "github.com/o/r.git/skills/s@v1", ` + stack.ActionsKey + `: [ { copy: { from: $SOURCE/shared, to: $TARGET/shared } }, { copy: { from: "${SOURCE}/policies/x", to: "${TARGET}/p/x" } } ] }
`,
	}
	for name, body := range styles {
		t.Run(name, func(t *testing.T) {
			s, err := parseStack(t, body)
			if err != nil {
				t.Fatal(err)
			}
			e := s.Skills[0]
			if e.Kind != stack.RefURL || e.URL != "github.com/o/r.git/skills/s" || e.Ref != "v1" {
				t.Errorf("entry = %+v", e)
			}
			if !reflect.DeepEqual(e.Actions, want) {
				t.Errorf("actions = %+v", e.Actions)
			}
		})
	}
}

func TestStringAndMappingEntriesMixInOneList(t *testing.T) {
	s, err := parseStack(t, "skills:\n  - a\n  - ref: b\n  - c\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Skills) != 3 || s.Skills[1].Name != "b" || s.Skills[2].Name != "c" {
		t.Errorf("skills = %+v", s.Skills)
	}
}

func TestMalformedActionsAreRejected(t *testing.T) {
	k := stack.ActionsKey
	cases := map[string]string{
		"unknown action":          "{copy: {from: $SOURCE/a, to: $TARGET/a}, move: {}}",
		"only an unknown action":  "{move: {from: $SOURCE/a, to: $TARGET/a}}",
		"unknown copy field":      "{copy: {from: $SOURCE/a, to: $TARGET/a, mode: x}}",
		"missing from":            "{copy: {to: $TARGET/a}}",
		"missing to":              "{copy: {from: $SOURCE/a}}",
		"from not under SOURCE":   "{copy: {from: shared, to: $TARGET/a}}",
		"from under TARGET":       "{copy: {from: $TARGET/a, to: $TARGET/a}}",
		"to under SOURCE":         "{copy: {from: $SOURCE/a, to: $SOURCE/a}}",
		"to bare":                 "{copy: {from: $SOURCE/a, to: a}}",
		"other variable":          "{copy: {from: $HOME/a, to: $TARGET/a}}",
		"variable in path":        "{copy: {from: $SOURCE/$NAME, to: $TARGET/a}}",
		"braced variable in path": "{copy: {from: $SOURCE/a, to: \"$TARGET/${NAME}\"}}",
		"typo root":               "{copy: {from: $SOURCES/a, to: $TARGET/a}}",
		"dotdot in from":          "{copy: {from: $SOURCE/../a, to: $TARGET/a}}",
		"dotdot in to":            "{copy: {from: $SOURCE/a, to: $TARGET/a/../../b}}",
		"absolute":                "{copy: {from: $SOURCE//etc/passwd, to: $TARGET/a}}",
		"root itself":             "{copy: {from: $SOURCE/, to: $TARGET/a}}",
		"dot only":                "{copy: {from: $SOURCE/., to: $TARGET/a}}",
		"not a mapping":           "copy",
		"copy not a mapping":      "{copy: shared}",
	}
	for name, action := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parseStack(t, "skills:\n  - {ref: s, "+k+": ["+action+"]}\n")
			if !stack.IsKind(err, stack.ErrInvalidAction) {
				t.Fatalf("err = %v, want invalid_action", err)
			}
		})
	}
}

func TestMalformedMappingEntriesAreRejected(t *testing.T) {
	k := stack.ActionsKey
	cases := map[string]string{
		"unknown entry field": "skills:\n  - {ref: s, extra: 1}\n",
		"missing ref":         "skills:\n  - {" + k + ": []}\n",
		"ref not a string":    "skills:\n  - {ref: [a]}\n",
		"actions not a list":  "skills:\n  - {ref: s, " + k + ": {copy: x}}\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := parseStack(t, body); !stack.IsKind(err, stack.ErrInvalidAction) {
				t.Fatalf("err = %v, want invalid_action", err)
			}
		})
	}
}

func TestActionsAreOnlyValidOnSkills(t *testing.T) {
	entry := "{ref: x, " + stack.ActionsKey + ": [{copy: {from: $SOURCE/a, to: $TARGET/a}}]}"
	for _, cat := range []string{"agents", "rules", "instructions", "commands", "hooks", "mcp", "settings", "workflows"} {
		t.Run(cat, func(t *testing.T) {
			_, err := parseStack(t, cat+":\n  - "+entry+"\n")
			if !stack.IsKind(err, stack.ErrInvalidAction) {
				t.Fatalf("err = %v, want invalid_action", err)
			}
			if !strings.Contains(err.Error(), "skills") {
				t.Errorf("the error does not say where actions are valid: %v", err)
			}
		})
	}
}

func TestActionPathsAreCleaned(t *testing.T) {
	s, err := parseStack(t, "skills:\n  - {ref: s, "+stack.ActionsKey+": [{copy: {from: $SOURCE/a/./b//c, to: $TARGET/x/./y}}]}\n")
	if err != nil {
		t.Fatal(err)
	}
	c := s.Skills[0].Actions[0].Copy
	if c.From != "a/b/c" || c.To != "x/y" {
		t.Errorf("copy = %+v", c)
	}
}
