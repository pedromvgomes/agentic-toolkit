package tests

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/claude"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// previewRender renders plan as a dry run and returns what it announced.
func previewRender(t *testing.T, dir string, scope claude.Scope, plan *resolver.Plan) string {
	t.Helper()
	var out bytes.Buffer
	if err := claude.Render(plan, claude.Options{
		Scope:       scope,
		ScopeRoot:   filepath.Join(dir, ".claude"),
		ProjectRoot: dir,
		DryRun:      true,
		Stdout:      &out,
	}); err != nil {
		t.Fatalf("Render dry-run: %v", err)
	}
	return out.String()
}

func mcpOnlyPlan() *resolver.Plan {
	return makePlan([]resolver.PlannedDefinition{
		pdMCPStdio("context7", "docs", "npx", nil, "default"),
	}, "default")
}

func TestDryRunOfAnMCPOnlyPlanNamesMCPJSONAlone(t *testing.T) {
	tmp := t.TempDir()
	out := previewRender(t, tmp, claude.ScopeProject, mcpOnlyPlan())

	want := "would update " + filepath.Join(tmp, ".mcp.json") + " (managed top-level keys)\n"
	if out != want {
		t.Errorf("preview = %q, want %q", out, want)
	}
}

func TestDryRunOfAnMCPOnlyPlanSaysNothingUnderUserScope(t *testing.T) {
	if out := previewRender(t, t.TempDir(), claude.ScopeUser, mcpOnlyPlan()); out != "" {
		t.Errorf("preview = %q, want nothing", out)
	}
}

func TestDryRunAnnouncesClearingEveryFileAgtkShares(t *testing.T) {
	tmp := t.TempDir()
	renderInstructionsInto(t, tmp, makePlan([]resolver.PlannedDefinition{
		pdInstruction("rule-a", "rule a", "rule A body", "default"),
		pdHook("h", "hook", "Stop", "", "true", "default"),
		pdMCPStdio("context7", "docs", "npx", nil, "default"),
	}, "default"))
	files := []string{
		filepath.Join(tmp, "CLAUDE.md"),
		filepath.Join(tmp, ".claude", "settings.json"),
		filepath.Join(tmp, ".mcp.json"),
	}
	before := make([]string, len(files))
	for i, f := range files {
		before[i] = mustRead(t, f)
	}

	out := previewRender(t, tmp, claude.ScopeProject, makePlan(nil, "default"))

	for _, want := range []string{
		"would update " + files[0] + " (clearing managed region)\n",
		"would update " + files[1] + " (clearing managed keys)\n",
		"would update " + files[2] + " (clearing managed keys)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("preview = %q, want a line %q", out, want)
		}
	}
	for i, f := range files {
		if got := mustRead(t, f); got != before[i] {
			t.Errorf("dry run changed %s", f)
		}
	}
}

func TestDryRunOfAnInstructionNamesClaudeMDAlone(t *testing.T) {
	tmp := t.TempDir()
	out := previewRender(t, tmp, claude.ScopeProject, makePlan([]resolver.PlannedDefinition{
		pdInstruction("rule-a", "rule a", "rule A body", "default"),
	}, "default"))

	want := "would update " + filepath.Join(tmp, "CLAUDE.md") + " (managed region)\n"
	if out != want {
		t.Errorf("preview = %q, want %q", out, want)
	}
}

func TestDryRunOfNothingInAnUntouchedProjectSaysNothing(t *testing.T) {
	if out := previewRender(t, t.TempDir(), claude.ScopeProject, makePlan(nil, "default")); out != "" {
		t.Errorf("preview = %q, want nothing", out)
	}
}

func TestDryRunRefusesThePermissionsTheRenderRefuses(t *testing.T) {
	plan := makePlan([]resolver.PlannedDefinition{
		pdSetting("perms", "perms", map[string]any{
			"permissions": map[string]any{"allow": "Bash"},
		}, "default"),
	}, "default")
	plan.EntryManifest = &stack.EntryManifest{Memory: &stack.MemoryConfig{}}
	tmp := t.TempDir()

	err := claude.Render(plan, claude.Options{
		Scope: claude.ScopeProject, ScopeRoot: filepath.Join(tmp, ".claude"), ProjectRoot: tmp, DryRun: true,
	})
	if err == nil {
		t.Fatal("dry run accepted a permissions value the render refuses")
	}
}
