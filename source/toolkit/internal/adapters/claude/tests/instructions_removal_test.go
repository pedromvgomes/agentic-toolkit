package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/claude"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

// renderInstructionsInto renders plan into a project rooted at dir.
func renderInstructionsInto(t *testing.T, dir string, plan *resolver.Plan) {
	t.Helper()
	if err := claude.Render(plan, claude.Options{
		Scope:       claude.ScopeProject,
		ScopeRoot:   filepath.Join(dir, ".claude"),
		ProjectRoot: dir,
	}); err != nil {
		t.Fatalf("Render: %v", err)
	}
}

func TestRenderingNoInstructionsStripsTheManagedRegionAndKeepsTheUsersContent(t *testing.T) {
	tmp := t.TempDir()
	original := "# My project\n\nCustom instructions for Claude.\n"
	if err := os.WriteFile(filepath.Join(tmp, "CLAUDE.md"), []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	renderInstructionsInto(t, tmp, makePlan([]resolver.PlannedDefinition{
		pdInstruction("rule-a", "rule a", "rule A body", "default"),
	}, "default"))

	renderInstructionsInto(t, tmp, makePlan(nil, "default"))

	got := mustRead(t, filepath.Join(tmp, "CLAUDE.md"))
	if strings.TrimRight(got, "\n") != strings.TrimRight(original, "\n") {
		t.Errorf("CLAUDE.md = %q, want the user's content alone %q", got, original)
	}
}

func TestRenderingNoInstructionsLeavesAFileWithoutABalancedRegionAlone(t *testing.T) {
	for name, content := range map[string]string{
		"no markers":      "# Mine\n",
		"end before open": "<!-- END AGTK MANAGED -->\n<!-- BEGIN AGTK MANAGED -->\n",
		"open alone":      "<!-- BEGIN AGTK MANAGED -->\nbody\n",
	} {
		t.Run(name, func(t *testing.T) {
			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "CLAUDE.md"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			renderInstructionsInto(t, tmp, makePlan(nil, "default"))
			if got := mustRead(t, filepath.Join(tmp, "CLAUDE.md")); got != content {
				t.Errorf("CLAUDE.md = %q, want it unchanged %q", got, content)
			}
		})
	}
}

func TestRenderingNoInstructionsCreatesNoFile(t *testing.T) {
	tmp := t.TempDir()
	renderInstructionsInto(t, tmp, makePlan(nil, "default"))
	if _, err := os.Stat(filepath.Join(tmp, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Errorf("CLAUDE.md exists after rendering no instructions: %v", err)
	}
}

func TestRenderingNoInstructionsStripsARegionThatIsTheWholeFile(t *testing.T) {
	tmp := t.TempDir()
	renderInstructionsInto(t, tmp, makePlan([]resolver.PlannedDefinition{
		pdInstruction("rule-a", "rule a", "rule A body", "default"),
	}, "default"))

	renderInstructionsInto(t, tmp, makePlan(nil, "default"))

	if got := mustRead(t, filepath.Join(tmp, "CLAUDE.md")); got != "" {
		t.Errorf("CLAUDE.md = %q, want it empty", got)
	}
}
