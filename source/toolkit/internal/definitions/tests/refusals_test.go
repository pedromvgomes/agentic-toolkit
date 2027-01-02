package tests

import (
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
)

func parseOne(cat definitions.Category, name, body string) error {
	_, err := definitions.ParseFile(fstest.MapFS{name: &fstest.MapFile{Data: []byte(body)}}, cat, name)
	return err
}

// A hook says what runs and when, in the one shape its handler type has.
func TestAHookIsRefusedUnlessItsHandlerIsWhole(t *testing.T) {
	for body, want := range map[string]definitions.ErrorKind{
		"handler: {type: command, command: x}": definitions.ErrMissingRequired,
		"event: SessionStart":                  definitions.ErrMissingRequired,
		"event: SessionStart\nhandler: {type: command, command: x, prompt: y}": definitions.ErrHandlerShape,
		"event: SessionStart\nhandler: {type: prompt}":                         definitions.ErrHandlerShape,
		"event: SessionStart\nhandler: {type: prompt, prompt: y, command: x}":  definitions.ErrHandlerShape,
		"event: SessionStart\nhandler: {type: prompt, prompt: y}":              "",
		"event: SessionStart\nhandler: {type: command, command: x}":            "",
	} {
		err := parseOne(definitions.CategoryHook, "h.yaml", "description: d\n"+body+"\n")
		if want == "" && err != nil || want != "" && !definitions.IsKind(err, want) {
			t.Errorf("the hook\n%s\ngave %v, want %q", body, err, want)
		}
	}
}

// A server is reached one way, and holds what that way needs and nothing of the other.
func TestAnMCPServerIsRefusedUnlessItsTransportIsWhole(t *testing.T) {
	for body, want := range map[string]definitions.ErrorKind{
		"command: x":       definitions.ErrMissingRequired,
		"transport: stdio": definitions.ErrMissingRequired,
		"transport: http":  definitions.ErrMissingRequired,
		"transport: sse":   definitions.ErrMissingRequired,
		"transport: http\nurl: https://x\ncommand: y":  definitions.ErrTransportConflict,
		"transport: http\nurl: https://x\nargs: [y]":   definitions.ErrTransportConflict,
		"transport: http\nurl: https://x\nenv: {A: b}": definitions.ErrTransportConflict,
		"transport: http\nurl: https://x":              "",
		"transport: stdio\ncommand: x":                 "",
	} {
		err := parseOne(definitions.CategoryMCP, "m.yaml", "description: d\n"+body+"\n")
		if want == "" && err != nil || want != "" && !definitions.IsKind(err, want) {
			t.Errorf("the server\n%s\ngave %v, want %q", body, err, want)
		}
	}
}

// An extension for a platform the definition does not list would never be rendered, in
// whichever category it is written.
func TestAnExtensionForAnUnlistedPlatformIsRefused(t *testing.T) {
	for _, c := range []struct {
		cat              definitions.Category
		file, head, tail string
		platform         string
	}{
		{definitions.CategoryRule, "r.md", "---\n", "extensions: {cursor: {description: x}}\n---\nbody\n", "cursor"},
		{definitions.CategoryCommand, "c.md", "---\n", "extensions: {copilot: {mode: ask}}\n---\nbody\n", "copilot"},
		{definitions.CategoryCommand, "c.md", "---\n", "extensions: {opencode: {agent: x}}\n---\nbody\n", "opencode"},
		{definitions.CategoryMCP, "m.yaml", "", "transport: stdio\ncommand: x\nextensions: {codex: {}}\n", "codex"},
	} {
		for platforms, refused := range map[string]bool{"[claude]": true, "[claude, " + c.platform + "]": false} {
			err := parseOne(c.cat, c.file, c.head+"description: d\nplatforms: "+platforms+"\n"+c.tail)
			if got := definitions.IsKind(err, definitions.ErrPlatformExtension); got != refused || !refused && err != nil {
				t.Errorf("a %s extension of a %s for %s gave %v, want it refused: %v", c.platform, c.cat, platforms, err, refused)
			}
		}
	}
}

// A definition lives where its category says, and one that is not there is an error of
// reading, not of shape.
func TestADefinitionOutOfPlaceIsRefused(t *testing.T) {
	const catalog = ".agentic-toolkit/catalog/"
	agent := &fstest.MapFile{Data: []byte("---\ndescription: d\n---\nbody\n")}
	fsys := fstest.MapFS{catalog + "agents/flat.md": agent, catalog + "agents/a/OTHER.md": agent}
	for path, want := range map[string]definitions.ErrorKind{
		catalog + "agents/flat.md":       definitions.ErrInvalidName,
		catalog + "agents/a/OTHER.md":    definitions.ErrInvalidName,
		catalog + "agents/gone/AGENT.md": definitions.ErrIO,
	} {
		if _, err := definitions.ParseInCatalog(fsys, path); !definitions.IsKind(err, want) {
			t.Errorf("%s gave %v, want %s", path, err, want)
		}
	}
	if _, err := definitions.ParseForeignSkill(fstest.MapFS{}, "x"); !definitions.IsKind(err, definitions.ErrIO) {
		t.Errorf("a foreign skill with no SKILL.md gave %v, want %s", err, definitions.ErrIO)
	}
	if err := parseOne(definitions.CategoryRule, ".md", "---\ndescription: d\n---\nbody\n"); !definitions.IsKind(err, definitions.ErrInvalidName) {
		t.Errorf("a file whose name is its extension gave %v, want %s", err, definitions.ErrInvalidName)
	}
}
