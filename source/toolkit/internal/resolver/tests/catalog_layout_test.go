package tests

import (
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
)

// A stack's root decides where its bare names resolve and nothing else: a
// stack listing only paths reads the files it names wherever the catalog sits.
func TestAStackListingOnlyPathsResolvesBesideAnOldCatalog(t *testing.T) {
	entryFS := withEntryManifest(map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"skills": {"./definitions/skills/foo"},
			"rules":  {"./definitions/rules/style.md"},
		}),
		"definitions/skills/foo/SKILL.md": validSkillBody("Foo skill"),
		"definitions/rules/style.md":      "---\ndescription: Style rule\n---\n\nbody\n",
	})

	plan, err := resolveEntry(t, entryFS, newFakeProvider())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if !planHas(plan, definitions.CategorySkill, "foo") || !planHas(plan, definitions.CategoryRule, "style") {
		t.Errorf("definitions = %+v", plan.Definitions)
	}
}
