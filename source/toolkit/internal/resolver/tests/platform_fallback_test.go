package tests

import (
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

func claudeOnlySkillBody(description string) string {
	return "---\ndescription: " + description + "\nplatforms: [claude]\n---\n\nbody\n"
}

// tidyStackFS is an ephemeral stack listing the skill "tidy" with body.
func tidyStackFS(body string) resolver.EphemeralStack {
	return resolver.EphemeralStack{
		FS: makeMapFS(map[string]string{
			"s.yaml": stackBody(nil, map[string][]string{"skills": {"tidy"}}),
			".agentic-toolkit/catalog/skills/tidy/SKILL.md": body,
		}),
		Path:    "s.yaml",
		Display: "s.yaml",
	}
}

// A winner narrowed to some platforms keeps the definition it displaced as
// the fallback of every platform it excludes, so those platforms still have
// a definition under the (category, name).
func TestAWinnerNarrowedToSomePlatformsKeepsTheDisplacedDefinitionForTheRest(t *testing.T) {
	ref := defaultStackURL + "/stacks/default.yaml@v1"
	projectFS := makeMapFS(map[string]string{entryManifestPath: entryBody([]string{ref}, "")})
	provider := newFakeProvider().register(defaultStackURL, "v1", upstreamFS())

	plan := mustResolveWith(t, projectFS, provider, tidyStackFS(claudeOnlySkillBody("Claude tidy")))

	tidy := planned(t, plan, definitions.CategorySkill, "tidy")
	if tidy.Definition.GetCommon().Description != "Claude tidy" {
		t.Fatalf("tidy = %q, want the ephemeral Claude-only one", tidy.Definition.GetCommon().Description)
	}
	if _, ok := tidy.Fallbacks[definitions.PlatformClaude]; ok {
		t.Errorf("tidy has a Claude fallback, but the winner targets Claude")
	}
	codex, ok := tidy.Fallbacks[definitions.PlatformCodex]
	if !ok {
		t.Fatalf("tidy has no Codex fallback: %+v", tidy.Fallbacks)
	}
	if codex.Definition.GetCommon().Description != "Upstream tidy" || codex.StackName != ref || codex.SourceURL != defaultStackURL {
		t.Errorf("Codex fallback = (%q, %q, %q), want the upstream tidy",
			codex.Definition.GetCommon().Description, codex.StackName, codex.SourceURL)
	}
	if codex.Fallbacks != nil {
		t.Errorf("a fallback carries fallbacks of its own: %+v", codex.Fallbacks)
	}

	collisions := plan.EphemeralCollisions()
	if len(collisions) != 1 {
		t.Fatalf("collisions = %+v, want tidy's", collisions)
	}
	if !contains(collisions[0].KeptFor, definitions.PlatformCodex) || contains(collisions[0].KeptFor, definitions.PlatformClaude) {
		t.Errorf("KeptFor = %v, want Codex and not Claude", collisions[0].KeptFor)
	}
}

// A later winner that targets every platform needs no fallback, even over a
// narrowed winner that had one.
func TestAWinnerTargetingEveryPlatformRecordsNoFallback(t *testing.T) {
	ref := defaultStackURL + "/stacks/default.yaml@v1"
	projectFS := makeMapFS(map[string]string{entryManifestPath: entryBody([]string{ref}, "")})
	provider := newFakeProvider().register(defaultStackURL, "v1", upstreamFS())

	plan := mustResolveWith(t, projectFS, provider,
		tidyStackFS(claudeOnlySkillBody("Claude tidy")),
		tidyStackFS(validSkillBody("Everywhere tidy")),
	)

	tidy := planned(t, plan, definitions.CategorySkill, "tidy")
	if tidy.Definition.GetCommon().Description != "Everywhere tidy" {
		t.Fatalf("tidy = %q, want the last ephemeral one", tidy.Definition.GetCommon().Description)
	}
	if tidy.Fallbacks != nil {
		t.Errorf("Fallbacks = %+v, want none", tidy.Fallbacks)
	}
	for _, d := range plan.Diagnostics {
		if d.Kind == resolver.DiagOverride && d.StackName == "with[1]:local:s.yaml" && d.KeptFor != nil {
			t.Errorf("KeptFor = %v, want none", d.KeptFor)
		}
	}
}

// A fallback carries through a chain of narrowed winners: a Claude-only
// winner over a Claude-only one still falls back, for Codex, to the
// definition that last targeted it.
func TestAFallbackCarriesThroughSuccessiveNarrowedWinners(t *testing.T) {
	ref := defaultStackURL + "/stacks/default.yaml@v1"
	projectFS := makeMapFS(map[string]string{entryManifestPath: entryBody([]string{ref}, "")})
	provider := newFakeProvider().register(defaultStackURL, "v1", upstreamFS())

	plan := mustResolveWith(t, projectFS, provider,
		tidyStackFS(claudeOnlySkillBody("First Claude tidy")),
		tidyStackFS(claudeOnlySkillBody("Second Claude tidy")),
	)

	tidy := planned(t, plan, definitions.CategorySkill, "tidy")
	codex, ok := tidy.Fallbacks[definitions.PlatformCodex]
	if !ok || codex.Definition.GetCommon().Description != "Upstream tidy" {
		t.Errorf("Codex fallback = %+v, want the upstream tidy", codex)
	}
	if got := tidy.Fallbacks[definitions.PlatformClaude]; !reflect.DeepEqual(got, resolver.PlannedDefinition{}) {
		t.Errorf("tidy has a Claude fallback, but the winner targets Claude")
	}
}

func contains(ps []definitions.Platform, p definitions.Platform) bool {
	for _, q := range ps {
		if q == p {
			return true
		}
	}
	return false
}

// upstreamRequiringFS is upstreamFS with a tidy that requires agents/helper,
// which the stack itself does not list.
func upstreamRequiringFS() fs.FS {
	return makeMapFS(map[string]string{
		"stacks/default.yaml":                             stackBody(nil, map[string][]string{"skills": {"tidy"}}),
		".agentic-toolkit/catalog/skills/tidy/SKILL.md":   bodyRequiring("Upstream tidy", "agents/helper"),
		".agentic-toolkit/catalog/agents/helper/AGENT.md": validAgentBody("Helper"),
	})
}

// A fallback is rendered on the platforms its winner excludes, so what it
// requires is pulled in even when the winner requires nothing, and carries
// the fallback's stack.
func TestAFallbacksRequirementsArePulledIn(t *testing.T) {
	ref := defaultStackURL + "/stacks/default.yaml@v1"
	projectFS := makeMapFS(map[string]string{entryManifestPath: entryBody([]string{ref}, "platforms: [claude, codex]\n")})
	provider := newFakeProvider().register(defaultStackURL, "v1", upstreamRequiringFS())

	plan := mustResolveWith(t, projectFS, provider, tidyStackFS(claudeOnlySkillBody("Claude tidy")))

	tidy := planned(t, plan, definitions.CategorySkill, "tidy")
	if _, ok := tidy.Fallbacks[definitions.PlatformCodex]; !ok {
		t.Fatalf("tidy has no Codex fallback: %+v", tidy.Fallbacks)
	}
	helper := planned(t, plan, definitions.CategoryAgent, "helper")
	if helper.StackName != ref || helper.SourceURL != defaultStackURL {
		t.Errorf("helper from (%q, %q), want the fallback's stack %q", helper.StackName, helper.SourceURL, ref)
	}
	if got := diagKinds(plan, resolver.DiagPulledRequirement); len(got) != 1 {
		t.Errorf("pulled diagnostics = %v, want one", got)
	}
}

// A fallback standing in only on a platform the consumer does not render is
// never rendered, so its requirements are neither pulled in nor reported
// unresolved.
func TestAFallbackOnAPlatformNotRenderedPullsInNothing(t *testing.T) {
	ref := defaultStackURL + "/stacks/default.yaml@v1"
	projectFS := makeMapFS(map[string]string{entryManifestPath: entryBody([]string{ref}, "")})
	provider := newFakeProvider().register(defaultStackURL, "v1", upstreamRequiringFS())

	plan := mustResolveWith(t, projectFS, provider, tidyStackFS(claudeOnlySkillBody("Claude tidy")))

	if _, ok := planned(t, plan, definitions.CategorySkill, "tidy").Fallbacks[definitions.PlatformCodex]; !ok {
		t.Fatalf("tidy has no Codex fallback")
	}
	for _, d := range plan.Definitions {
		if d.Category == definitions.CategoryAgent && d.Name == "helper" {
			t.Errorf("helper is in the plan, but only the Codex fallback requires it and Codex is not rendered: %+v", d)
		}
	}
	if got := diagKinds(plan, resolver.DiagPulledRequirement); len(got) != 0 {
		t.Errorf("pulled diagnostics = %v, want none", got)
	}
	for _, msg := range diagKinds(plan, resolver.DiagUnresolvedRequirement) {
		if strings.Contains(msg, "helper") {
			t.Errorf("unresolved diagnostic names helper: %q", msg)
		}
	}
}

// A winner targeting every platform leaves no fallback, so a requirement only
// the displaced definition declared is not pulled in.
func TestADisplacedDefinitionWithNoFallbackPullsInNothing(t *testing.T) {
	ref := defaultStackURL + "/stacks/default.yaml@v1"
	projectFS := makeMapFS(map[string]string{entryManifestPath: entryBody([]string{ref}, "")})
	provider := newFakeProvider().register(defaultStackURL, "v1", upstreamRequiringFS())

	plan := mustResolveWith(t, projectFS, provider, tidyStackFS(validSkillBody("Everywhere tidy")))

	if tidy := planned(t, plan, definitions.CategorySkill, "tidy"); tidy.Fallbacks != nil {
		t.Fatalf("Fallbacks = %+v, want none", tidy.Fallbacks)
	}
	for _, d := range plan.Definitions {
		if d.Category == definitions.CategoryAgent && d.Name == "helper" {
			t.Errorf("helper is in the plan, but nothing rendered requires it: %+v", d)
		}
	}
	if got := diagKinds(plan, resolver.DiagPulledRequirement); len(got) != 0 {
		t.Errorf("pulled diagnostics = %v, want none", got)
	}
}
