package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

func TestRenderParseErrorLabelsEachField(t *testing.T) {
	pe := &stack.ParseError{
		Path:    "/tmp/.agentic-toolkit/manifest.yaml",
		Kind:    stack.ErrInvalidEntry,
		Message: "skills[0]: skill name \"foo/bar\" cannot contain '/'; only commands support nested names like 'group/cmd'",
	}
	got := renderParseError(pe)

	want := "failed to parse stack manifest\n" +
		"file:    /tmp/.agentic-toolkit/manifest.yaml\n" +
		"reason:  invalid_entry\n" +
		"detail:  skills[0]: skill name \"foo/bar\" cannot contain '/'; only commands support nested names like 'group/cmd'"
	if got != want {
		t.Errorf("renderParseError =\n%s\nwant\n%s", got, want)
	}
}

func TestRenderParseErrorPutsLineAndColumnOnTheFileRow(t *testing.T) {
	pe := &stack.ParseError{
		Path:    "x.yaml",
		Line:    3,
		Column:  5,
		Kind:    stack.ErrYAMLSyntax,
		Message: "unexpected token\nat the second line",
	}
	got := renderParseError(pe)
	for _, want := range []string{"file:    x.yaml:3:5\n", "detail:  unexpected token\n         at the second line"} {
		if !strings.Contains(got, want) {
			t.Errorf("renderParseError lacks %q:\n%s", want, got)
		}
	}
}

func TestRenderParseErrorOmitsAnUnknownColumnFromTheFileRow(t *testing.T) {
	pe := &stack.ParseError{
		Path:    "x.yaml",
		Line:    3,
		Kind:    stack.ErrYAMLSyntax,
		Message: "unexpected token",
	}
	got := renderParseError(pe)
	if !strings.Contains(got, "file:    x.yaml:3\n") {
		t.Errorf("renderParseError does not print the line alone on the file row:\n%s", got)
	}
}

// A manifest that does not parse is reported by the App as labelled rows
// under agtk's name, its path printed once.
func TestTheAppRendersAManifestThatDoesNotParseAsLabelledRows(t *testing.T) {
	work := t.TempDir()
	manifest := filepath.Join(work, filepath.FromSlash(ConfigFileName))
	if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte("stacks: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	env := isolatedSpecEnv(t, work, &bytes.Buffer{}, &stderr)
	if code := ExecuteApp(Options{Env: env}, []string{"plan", "--cache", t.TempDir()}); code != 1 {
		t.Fatalf("plan over a broken manifest exited %d, want 1: %s", code, stderr.String())
	}
	got := stderr.String()
	for _, want := range []string{"agtk: failed to parse stack manifest\n", "  file:    " + manifest, "  reason:  "} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr lacks %q:\n%s", want, got)
		}
	}
	if c := strings.Count(got, manifest); c != 1 {
		t.Errorf("the path appeared %d times, want 1:\n%s", c, got)
	}
}
