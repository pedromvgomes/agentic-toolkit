package tests

import (
	"io/fs"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// TestResolveStack_NoEntryManifest_NoConventionScan pins what a stack-only
// resolve contains: the named stack's entries and nothing else. Convention
// scanning belongs to an entry manifest, so a tree that happens to hold an
// `.agentic-toolkit/definitions/` root contributes nothing here.
func TestResolveStack_NoEntryManifest_NoConventionScan(t *testing.T) {
	fsys := makeMapFS(map[string]string{
		"stacks/default.yaml":                               stackBody(nil, map[string][]string{"skills": {"tidy"}}),
		".agentic-toolkit/catalog/skills/tidy/SKILL.md":     validSkillBody("Tidy skill"),
		".agentic-toolkit/definitions/instructions/repo.md": validInstructionBody("Repo-scoped instruction"),
	})

	st, err := stack.ParseInFS(fsys, "stacks/default.yaml")
	if err != nil {
		t.Fatalf("parse stack: %v", err)
	}
	plan, err := resolver.ResolveStack(st, fsys, "stacks/default.yaml", newFakeProvider())
	if err != nil {
		t.Fatalf("resolve stack: %v", err)
	}

	if plan.EntryManifest != nil {
		t.Errorf("EntryManifest = %+v, want nil", plan.EntryManifest)
	}
	if len(plan.Definitions) != 1 {
		t.Fatalf("definitions = %+v, want only the stack's own entry", plan.Definitions)
	}
	d := plan.Definitions[0]
	if d.Category != definitions.CategorySkill || d.Name != "tidy" {
		t.Errorf("got (%s, %q), want (skill, \"tidy\")", d.Category, d.Name)
	}
	// The stack declared this entry; nothing scanned it, whatever its empty
	// StackName says about which stack is the entry point.
	if d.Scanned {
		t.Error("Scanned = true, want false for an entry the stack declares")
	}
}

// TestResolveStack_EffectivePlatforms_DefaultsToClaude covers the platforms:
// field having no manifest to come from.
func TestResolveStack_EffectivePlatforms_DefaultsToClaude(t *testing.T) {
	fsys := makeMapFS(map[string]string{
		"stacks/default.yaml": "root: definitions\n",
	})
	st, err := stack.ParseInFS(fsys, "stacks/default.yaml")
	if err != nil {
		t.Fatalf("parse stack: %v", err)
	}
	plan, err := resolver.ResolveStack(st, fsys, "stacks/default.yaml", newFakeProvider())
	if err != nil {
		t.Fatalf("resolve stack: %v", err)
	}
	got := plan.EffectivePlatforms()
	if len(got) != 1 || got[0] != definitions.PlatformClaude {
		t.Errorf("platforms = %v, want [%s]", got, definitions.PlatformClaude)
	}
}

// narrowingStack is a stack extending the upstream stack whose tidy requires
// agents/helper, and listing its own Claude-only tidy over it, so the
// upstream tidy is the Codex fallback and helper is only its requirement.
func narrowingStack(t *testing.T) (*stack.Stack, fs.FS, *fakeProvider) {
	t.Helper()
	ref := defaultStackURL + "/stacks/default.yaml@v1"
	fsys := makeMapFS(map[string]string{
		"stacks/s.yaml": stackBody([]string{ref}, map[string][]string{"skills": {"tidy"}}),
		".agentic-toolkit/catalog/skills/tidy/SKILL.md": claudeOnlySkillBody("Claude tidy"),
	})
	st, err := stack.ParseInFS(fsys, "stacks/s.yaml")
	if err != nil {
		t.Fatalf("parse stack: %v", err)
	}
	return st, fsys, newFakeProvider().register(defaultStackURL, "v1", upstreamRequiringFS())
}

func hasDefinition(plan *resolver.Plan, cat definitions.Category, name string) bool {
	for _, d := range plan.Definitions {
		if d.Category == cat && d.Name == name {
			return true
		}
	}
	return false
}

// A stack resolved on its own renders for Claude alone, so a requirement only
// its Codex fallback declares is not pulled in.
func TestResolveStackPullsInNoRequirementOfANonClaudeFallback(t *testing.T) {
	st, fsys, provider := narrowingStack(t)
	plan, err := resolver.ResolveStack(st, fsys, "stacks/s.yaml", provider)
	if err != nil {
		t.Fatalf("resolve stack: %v", err)
	}
	if _, ok := planned(t, plan, definitions.CategorySkill, "tidy").Fallbacks[definitions.PlatformCodex]; !ok {
		t.Fatalf("tidy has no Codex fallback")
	}
	if hasDefinition(plan, definitions.CategoryAgent, "helper") {
		t.Error("helper is in the plan, but only the Codex fallback requires it and the stack renders for Claude")
	}
}

// A stack resolved for every platform, as a catalog publishes it, pulls in
// what its Codex fallback requires, from the fallback's source.
func TestResolveStackForEveryPlatformPullsInANonClaudeFallbacksRequirement(t *testing.T) {
	st, fsys, provider := narrowingStack(t)
	plan, err := resolver.ResolveStackFor(st, fsys, "stacks/s.yaml", provider, definitions.AllPlatforms)
	if err != nil {
		t.Fatalf("resolve stack: %v", err)
	}
	helper := planned(t, plan, definitions.CategoryAgent, "helper")
	if helper.SourceURL != defaultStackURL {
		t.Errorf("helper from %q, want the fallback's source %q", helper.SourceURL, defaultStackURL)
	}
}
