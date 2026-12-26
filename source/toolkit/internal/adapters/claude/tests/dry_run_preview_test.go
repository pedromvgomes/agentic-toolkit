package tests

import (
	"bytes"
	"os"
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

// A dropped deny or ask rule widens what an agent session may do, so both the
// preview and the render name it, whether or not an earlier render owned the key.
func TestARenderNamesTheRestrictingRulesItDrops(t *testing.T) {
	supplied := map[string]any{"allow": []any{"Bash(ls)"}, "deny": []any{"Read(./kept)"}}
	for name, tc := range map[string]struct {
		file string
		plan *resolver.Plan
	}{
		"first render": {
			file: `{"permissions":{"allow":["Bash(mine)"],"deny":["Read(./.env)","Read(./kept)"],"ask":["Bash(git push)"]}}`,
			plan: makePlan([]resolver.PlannedDefinition{
				pdSetting("perms", "perms", map[string]any{"permissions": supplied}, "default"),
			}, "default"),
		},
		"clearing a managed key": {
			file: `{"_meta":{"agtk":{"managed":["permissions"]}},"permissions":{"deny":["Read(./.env)"],"ask":["Bash(git push)"]}}`,
			plan: makePlan(nil, "default"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			tmp := t.TempDir()
			settings := filepath.Join(tmp, ".claude", "settings.json")
			if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(settings, []byte(tc.file), 0o644); err != nil {
				t.Fatal(err)
			}
			lines := func(verb string) string {
				return verb + ` permissions.deny rule "Read(./.env)" from ` + settings + ": no definition supplies it\n" +
					verb + ` permissions.ask rule "Bash(git push)" from ` + settings + ": no definition supplies it\n"
			}

			if out := previewRender(t, tmp, claude.ScopeProject, tc.plan); !strings.HasSuffix(out, lines("would drop")) || strings.Count(out, "would drop") != 2 {
				t.Errorf("preview = %q, want it to end with %q", out, lines("would drop"))
			}
			if got := mustRead(t, settings); got != tc.file {
				t.Errorf("dry run changed settings.json: %s", got)
			}

			var out bytes.Buffer
			if err := claude.Render(tc.plan, claude.Options{
				Scope: claude.ScopeProject, ScopeRoot: filepath.Join(tmp, ".claude"), ProjectRoot: tmp, Stdout: &out,
			}); err != nil {
				t.Fatalf("Render: %v", err)
			}
			if !strings.Contains(out.String(), lines("dropped")) || strings.Count(out.String(), "dropped") != 2 {
				t.Errorf("render output = %q, want it to hold %q", out.String(), lines("dropped"))
			}
		})
	}
}
