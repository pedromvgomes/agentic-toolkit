package tests

import (
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
)

// A `#` reference expands before the stack is identified and the source is
// pinned, so a manifest naming one stack by its short and its long form
// visits it once and locks one source, and a `#` skill from the same
// repository at the same ref adds no second pin.
func TestResolve_ShortAndLongCatalogReferenceAreOnePin(t *testing.T) {
	upstreamFS := makeMapFS(map[string]string{
		".agentic-toolkit/catalog/stacks/default.yaml": stackBody(nil, map[string][]string{
			"skills": {"upstream"},
		}),
		".agentic-toolkit/catalog/skills/upstream/SKILL.md": validSkillBody("Upstream skill"),
		".agentic-toolkit/catalog/skills/extra/SKILL.md":    validSkillBody("Extra skill"),
	})
	provider := newFakeProvider().register("github.com/foo/bar.git", "main", upstreamFS)

	entryFS := makeMapFS(map[string]string{
		".agentic-toolkit/manifest.yaml": entryBody([]string{
			"github.com/foo/bar.git#default.yaml@main",
			"github.com/foo/bar.git/.agentic-toolkit/catalog/stacks/default.yaml@main",
			"./stack.yaml",
		}, ""),
		"stack.yaml": stackBody(nil, map[string][]string{
			"skills": {"github.com/foo/bar.git#extra@main"},
		}),
	})

	plan, err := resolveEntry(t, entryFS, provider)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if !planHas(plan, definitions.CategorySkill, "upstream") || !planHas(plan, definitions.CategorySkill, "extra") {
		t.Errorf("definitions = %+v", plan.Definitions)
	}

	want := "github.com/foo/bar.git/.agentic-toolkit/catalog/stacks/default.yaml@main"
	stacks := 0
	for _, id := range plan.StackOrder {
		if id == want {
			stacks++
		}
	}
	if stacks != 1 {
		t.Errorf("stack %q visited %d times, want once: %v", want, stacks, plan.StackOrder)
	}

	lock, err := plan.Lockfile()
	if err != nil {
		t.Fatalf("Lockfile: %v", err)
	}
	if len(lock.Sources) != 1 {
		t.Fatalf("lockfile sources = %+v, want one pin", lock.Sources)
	}
	if got := lock.Sources[0]; got.URL != "github.com/foo/bar.git" || got.Ref != "main" {
		t.Errorf("pin = %+v", got)
	}
}
