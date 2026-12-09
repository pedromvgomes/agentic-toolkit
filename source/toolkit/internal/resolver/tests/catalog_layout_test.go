package tests

import (
	"errors"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

// A stack whose bare names resolve under the default catalog, in a tree that
// keeps its catalog in a root definitions/, fails naming the move.
func TestABareNameOverAnOldCatalogFailsNamingTheMove(t *testing.T) {
	entryFS := withEntryManifest(map[string]string{
		"stack.yaml":                      stackBody(nil, map[string][]string{"skills": {"foo"}}),
		"definitions/skills/foo/SKILL.md": validSkillBody("Foo skill"),
	})

	_, err := resolveEntry(t, entryFS, newFakeProvider())
	if !errors.Is(err, resolver.ErrOldCatalogLayout) {
		t.Fatalf("err = %v, want ErrOldCatalogLayout", err)
	}
	for _, want := range []string{
		"mkdir -p .agentic-toolkit && git mv definitions .agentic-toolkit/catalog",
		"git mv stacks .agentic-toolkit/catalog/stacks",
		"set `root: definitions` in the stack",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("failure lacks %q:\n%v", want, err)
		}
	}
}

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

// A root definitions/ that is not a directory is not a catalog, so a bare
// name that misses is reported as missing rather than as the old layout.
func TestADefinitionsFileIsNotAnOldCatalog(t *testing.T) {
	entryFS := withEntryManifest(map[string]string{
		"stack.yaml":  stackBody(nil, map[string][]string{"skills": {"foo"}}),
		"definitions": "not a directory\n",
	})

	_, err := resolveEntry(t, entryFS, newFakeProvider())
	if errors.Is(err, resolver.ErrOldCatalogLayout) {
		t.Errorf("a definitions file was read as an old catalog: %v", err)
	}
}
