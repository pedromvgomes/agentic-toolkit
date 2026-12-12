package tests

import (
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

// resolveWith parses the entry manifest in entryFS and resolves it with the
// given ephemeral stacks applied over it.
func resolveWith(t *testing.T, entryFS fs.FS, provider *fakeProvider, with ...resolver.EphemeralStack) (*resolver.Plan, error) {
	t.Helper()
	return resolver.ResolveWith(parseEntry(t, entryFS, entryManifestPath), entryFS, provider, with)
}

func mustResolveWith(t *testing.T, entryFS fs.FS, provider *fakeProvider, with ...resolver.EphemeralStack) *resolver.Plan {
	t.Helper()
	plan, err := resolveWith(t, entryFS, provider, with...)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	return plan
}

func planned(t *testing.T, plan *resolver.Plan, cat definitions.Category, name string) resolver.PlannedDefinition {
	t.Helper()
	for _, d := range plan.Definitions {
		if d.Category == cat && d.Name == name {
			return d
		}
	}
	t.Fatalf("no %s %q in the plan: %+v", cat, name, plan.Definitions)
	return resolver.PlannedDefinition{}
}

func collisionNames(plan *resolver.Plan) []string {
	var out []string
	for _, d := range plan.EphemeralCollisions() {
		out = append(out, d.Category.CategoryDir()+"/"+d.Name)
	}
	return out
}

const defaultStackURL = "github.com/up/toolkit.git"

// upstreamFS is a remote catalog whose stacks/default.yaml lists the skill
// "tidy", the shape of a consumer's shared default stack.
func upstreamFS() fs.FS {
	return makeMapFS(map[string]string{
		"stacks/default.yaml":                           stackBody(nil, map[string][]string{"skills": {"tidy"}}),
		".agentic-toolkit/catalog/skills/tidy/SKILL.md": validSkillBody("Upstream tidy"),
	})
}

// The ephemeral stacks follow the entry manifest in StackOrder, in the order
// given, so every order-dependent merge an adapter runs lets them win.
func TestEphemeralStacksFollowTheEntryManifestInTheOrderGiven(t *testing.T) {
	entryFS := makeMapFS(map[string]string{
		entryManifestPath: entryBody([]string{"./stacks/a.yaml"}, ""),
		"stacks/a.yaml":   emptyStack,
	})
	first := makeMapFS(map[string]string{
		"one.yaml":  "extends:\n  - ./base.yaml\n",
		"base.yaml": emptyStack,
	})
	second := makeMapFS(map[string]string{"two.yaml": emptyStack})

	plan := mustResolveWith(t, entryFS, newFakeProvider(),
		resolver.EphemeralStack{FS: first, Path: "one.yaml", Display: "../one.yaml"},
		resolver.EphemeralStack{FS: second, Path: "two.yaml", Display: "/tmp/two.yaml"},
	)

	wantOrder := []string{
		"local:stacks/a.yaml",
		"",
		"with[0]:local:base.yaml",
		"with[0]:local:one.yaml",
		"with[1]:local:two.yaml",
	}
	if !reflect.DeepEqual(plan.StackOrder, wantOrder) {
		t.Errorf("StackOrder = %q, want %q", plan.StackOrder, wantOrder)
	}
	wantEphemeral := []resolver.PlannedEphemeral{
		{Display: "../one.yaml", Identifier: "with[0]:local:one.yaml", Closure: []string{"with[0]:local:base.yaml", "with[0]:local:one.yaml"}},
		{Display: "/tmp/two.yaml", Identifier: "with[1]:local:two.yaml", Closure: []string{"with[1]:local:two.yaml"}},
	}
	if !reflect.DeepEqual(plan.Ephemeral, wantEphemeral) {
		t.Errorf("Ephemeral = %+v, want %+v", plan.Ephemeral, wantEphemeral)
	}
}

// An ephemeral stack that is the same file as a stack the entry manifest
// composes, extending the same local child, gets identifiers of its own:
// sharing "local:<path>" would make the visited set skip it and the
// adapters' order index place its contributions where the entry manifest's
// copy sits.
func TestAnEphemeralStackDoesNotShareIdentifiersWithTheSameLocalStack(t *testing.T) {
	projectFS := makeMapFS(map[string]string{
		entryManifestPath:    entryBody([]string{"./stacks/shared.yaml"}, ""),
		"stacks/shared.yaml": stackBody([]string{"./base.yaml"}, map[string][]string{"skills": {"tidy"}}),
		"stacks/base.yaml":   stackBody(nil, map[string][]string{"agents": {"helper"}}),
		".agentic-toolkit/catalog/skills/tidy/SKILL.md":   validSkillBody("Tidy"),
		".agentic-toolkit/catalog/agents/helper/AGENT.md": validAgentBody("Helper"),
	})

	plan := mustResolveWith(t, projectFS, newFakeProvider(),
		resolver.EphemeralStack{FS: projectFS, Path: "stacks/shared.yaml", Display: "stacks/shared.yaml"})

	wantOrder := []string{
		"local:stacks/base.yaml",
		"local:stacks/shared.yaml",
		"",
		"with[0]:local:stacks/base.yaml",
		"with[0]:local:stacks/shared.yaml",
	}
	if !reflect.DeepEqual(plan.StackOrder, wantOrder) {
		t.Errorf("StackOrder = %q, want %q", plan.StackOrder, wantOrder)
	}
	if got := planned(t, plan, definitions.CategorySkill, "tidy").StackName; got != "with[0]:local:stacks/shared.yaml" {
		t.Errorf("tidy StackName = %q, want the ephemeral stack's", got)
	}
	if got := planned(t, plan, definitions.CategoryAgent, "helper").StackName; got != "with[0]:local:stacks/base.yaml" {
		t.Errorf("helper StackName = %q, want the ephemeral closure's child", got)
	}
	// The same files from the same filesystem displace nothing worth saying.
	if got := collisionNames(plan); len(got) != 0 {
		t.Errorf("collisions = %v, want none", got)
	}
}

// Each ephemeral walk starts with a fresh visited set, so a closure the entry
// manifest already composes is applied again and its definitions beat a
// local one of the same name. That collision is reported; the source is
// pinned once.
func TestAClosureTheEntryManifestComposesIsReappliedAndBeatsLocalContent(t *testing.T) {
	ref := defaultStackURL + "/stacks/default.yaml@v1"
	projectFS := makeMapFS(map[string]string{
		entryManifestPath: entryBody([]string{ref}, ""),
		".agentic-toolkit/definitions/skills/tidy/SKILL.md": validSkillBody("Local tidy"),
	})
	withFS := makeMapFS(map[string]string{"try.yaml": stackBody([]string{ref}, nil)})
	provider := newFakeProvider().register(defaultStackURL, "v1", upstreamFS())

	plan := mustResolveWith(t, projectFS, provider,
		resolver.EphemeralStack{FS: withFS, Path: "try.yaml", Display: "try.yaml"})

	tidy := planned(t, plan, definitions.CategorySkill, "tidy")
	if tidy.StackName != "with[0]:"+ref || tidy.SourceURL != defaultStackURL {
		t.Errorf("tidy from (%q, %q), want the re-applied upstream stack", tidy.StackName, tidy.SourceURL)
	}
	if tidy.Definition.GetCommon().Description != "Upstream tidy" {
		t.Errorf("tidy = %q, want the upstream one", tidy.Definition.GetCommon().Description)
	}

	collisions := plan.EphemeralCollisions()
	if len(collisions) != 1 || collisions[0].Name != "tidy" || collisions[0].OverriddenStack != "" {
		t.Errorf("collisions = %+v, want tidy displacing the entry manifest's own", collisions)
	}

	var pins int
	for _, s := range plan.Sources {
		if s.URL == defaultStackURL {
			pins++
			if s.Ref != "v1" || s.SHA != "sha:"+defaultStackURL+"@v1" {
				t.Errorf("source = %+v, want the locked v1 pin", s)
			}
		}
	}
	if pins != 1 {
		t.Errorf("sources = %+v, want one pin for %s", plan.Sources, defaultStackURL)
	}
}

// A closure re-applied over its own earlier copy displaces the same
// definition from the same source: the override is recorded as such and not
// reported as a collision.
func TestReapplyingTheSameClosureReportsNoCollision(t *testing.T) {
	ref := defaultStackURL + "/stacks/default.yaml@v1"
	projectFS := makeMapFS(map[string]string{entryManifestPath: entryBody([]string{ref}, "")})
	withFS := makeMapFS(map[string]string{"try.yaml": stackBody([]string{ref}, nil)})
	provider := newFakeProvider().register(defaultStackURL, "v1", upstreamFS())

	plan := mustResolveWith(t, projectFS, provider,
		resolver.EphemeralStack{FS: withFS, Path: "try.yaml", Display: "try.yaml"})

	var override *resolver.Diagnostic
	for i, d := range plan.Diagnostics {
		if d.Kind == resolver.DiagOverride && d.Name == "tidy" {
			override = &plan.Diagnostics[i]
		}
	}
	if override == nil {
		t.Fatalf("no override recorded for the re-applied tidy: %+v", plan.Diagnostics)
	}
	if !override.SameDefinition || override.OverriddenStack != ref || override.StackName != "with[0]:"+ref {
		t.Errorf("override = %+v, want the same definition displacing %q", override, ref)
	}
	if got := collisionNames(plan); len(got) != 0 {
		t.Errorf("collisions = %v, want none", got)
	}
}

// The same skill file listed with copy actions of its own is a different
// definition: the winner's actions are the ones rendered, so the override is
// a collision. Listed with the same actions it is the same definition.
func TestTheSameSkillFileWithOtherActionsIsACollision(t *testing.T) {
	const withCopy = "skills:\n  - ref: tidy\n    actions:\n      - copy: { from: $SOURCE/extra, to: $TARGET/extra }\n"
	cases := []struct {
		name          string
		entry, with   string
		wantCollision bool
	}{
		{"action added", stackBody(nil, map[string][]string{"skills": {"tidy"}}), withCopy, true},
		{"action dropped", withCopy, stackBody(nil, map[string][]string{"skills": {"tidy"}}), true},
		{"same actions", withCopy, withCopy, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			projectFS := makeMapFS(map[string]string{
				entryManifestPath: entryBody([]string{"./stacks/a.yaml"}, ""),
				"stacks/a.yaml":   tc.entry,
				"stacks/b.yaml":   tc.with,
				".agentic-toolkit/catalog/skills/tidy/SKILL.md": validSkillBody("Tidy"),
			})

			plan := mustResolveWith(t, projectFS, newFakeProvider(),
				resolver.EphemeralStack{FS: projectFS, Path: "stacks/b.yaml", Display: "stacks/b.yaml"})

			var override *resolver.Diagnostic
			for i, d := range plan.Diagnostics {
				if d.Kind == resolver.DiagOverride && d.Name == "tidy" {
					override = &plan.Diagnostics[i]
				}
			}
			if override == nil {
				t.Fatalf("no override recorded for tidy: %+v", plan.Diagnostics)
			}
			if override.SameDefinition == tc.wantCollision {
				t.Errorf("SameDefinition = %v, want %v", override.SameDefinition, !tc.wantCollision)
			}
			got := collisionNames(plan)
			if tc.wantCollision && !reflect.DeepEqual(got, []string{"skills/tidy"}) {
				t.Errorf("collisions = %v, want skills/tidy", got)
			}
			if !tc.wantCollision && len(got) != 0 {
				t.Errorf("collisions = %v, want none", got)
			}
		})
	}
}

// With several ephemeral stacks, a later one beats an earlier one.
func TestALaterEphemeralStackBeatsAnEarlierOne(t *testing.T) {
	projectFS := makeMapFS(map[string]string{entryManifestPath: entryBody(nil, "")})
	first := makeMapFS(map[string]string{
		"s.yaml": stackBody(nil, map[string][]string{"skills": {"tidy"}}),
		".agentic-toolkit/catalog/skills/tidy/SKILL.md": validSkillBody("First"),
	})
	second := makeMapFS(map[string]string{
		"s.yaml": stackBody(nil, map[string][]string{"skills": {"tidy"}}),
		".agentic-toolkit/catalog/skills/tidy/SKILL.md": validSkillBody("Second"),
	})

	plan := mustResolveWith(t, projectFS, newFakeProvider(),
		resolver.EphemeralStack{FS: first, Path: "s.yaml", Display: "first/s.yaml"},
		resolver.EphemeralStack{FS: second, Path: "s.yaml", Display: "second/s.yaml"},
	)

	tidy := planned(t, plan, definitions.CategorySkill, "tidy")
	if tidy.StackName != "with[1]:local:s.yaml" || tidy.Definition.GetCommon().Description != "Second" {
		t.Errorf("tidy = (%q, %q), want the second stack's", tidy.StackName, tidy.Definition.GetCommon().Description)
	}
	collisions := plan.EphemeralCollisions()
	if len(collisions) != 1 || collisions[0].OverriddenStack != "with[0]:local:s.yaml" {
		t.Errorf("collisions = %+v, want the first stack's tidy displaced", collisions)
	}
}

// A bare name resolves under the ephemeral stack's FS root, at the default
// convention root or the one `root:` names, wherever the stack file sits.
func TestAnEphemeralStacksBareNamesResolveUnderItsFSRoot(t *testing.T) {
	projectFS := makeMapFS(map[string]string{entryManifestPath: entryBody(nil, "")})
	withFS := makeMapFS(map[string]string{
		"stacks/default.yaml":                           stackBody([]string{"./custom.yaml"}, map[string][]string{"skills": {"tidy"}}),
		"stacks/custom.yaml":                            "root: lib\n" + stackBody(nil, map[string][]string{"agents": {"helper"}}),
		".agentic-toolkit/catalog/skills/tidy/SKILL.md": validSkillBody("Tidy"),
		"lib/agents/helper/AGENT.md":                    validAgentBody("Helper"),
	})

	plan := mustResolveWith(t, projectFS, newFakeProvider(),
		resolver.EphemeralStack{FS: withFS, Path: "stacks/default.yaml", Display: "kit/stacks/default.yaml"})

	if got := planned(t, plan, definitions.CategorySkill, "tidy").EntryPath; got != "SKILL.md" {
		t.Errorf("tidy EntryPath = %q", got)
	}
	if got := planned(t, plan, definitions.CategoryAgent, "helper").StackName; got != "with[0]:local:stacks/custom.yaml" {
		t.Errorf("helper StackName = %q, want the `root:` stack's", got)
	}
}

// A path that climbs out of the ephemeral stack's FS root is refused, naming
// the stack as the person gave it.
func TestAnEphemeralStackPathLeavingItsRootIsRefused(t *testing.T) {
	projectFS := makeMapFS(map[string]string{entryManifestPath: entryBody(nil, "")})
	cases := map[string]string{
		"extends": stackBody([]string{"./../../outside.yaml"}, nil),
		"entry":   stackBody(nil, map[string][]string{"rules": {"./../../outside.md"}}),
		"root":    "root: ../elsewhere\n" + stackBody(nil, map[string][]string{"skills": {"tidy"}}),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			withFS := makeMapFS(map[string]string{"stacks/s.yaml": body})
			_, err := resolveWith(t, projectFS, newFakeProvider(),
				resolver.EphemeralStack{FS: withFS, Path: "stacks/s.yaml", Display: "kit/s.yaml"})
			if err == nil {
				t.Fatal("resolve succeeded, want a refusal")
			}
			if !strings.Contains(err.Error(), "leaves the root") || !strings.Contains(err.Error(), `"kit/s.yaml"`) {
				t.Errorf("error = %v, want the root refusal naming the stack", err)
			}
		})
	}

	t.Run("stack path", func(t *testing.T) {
		_, err := resolveWith(t, projectFS, newFakeProvider(),
			resolver.EphemeralStack{FS: makeMapFS(nil), Path: "../s.yaml", Display: "../s.yaml"})
		if err == nil || !strings.Contains(err.Error(), "leaves the root") {
			t.Errorf("error = %v, want the root refusal", err)
		}
	})
}

// A requirement of an ephemeral stack's definition is pulled in from that
// stack's source and carries its identifier, so it is pruned with it.
func TestARequirementOfAnEphemeralDefinitionCarriesItsStack(t *testing.T) {
	projectFS := makeMapFS(map[string]string{entryManifestPath: entryBody(nil, "")})
	withFS := makeMapFS(map[string]string{
		"s.yaml": stackBody(nil, map[string][]string{"skills": {"wrap"}}),
		".agentic-toolkit/catalog/skills/wrap/SKILL.md":     bodyRequiring("Wraps", "agents/reviewer"),
		".agentic-toolkit/catalog/agents/reviewer/AGENT.md": validAgentBody("Reviews"),
	})

	plan := mustResolveWith(t, projectFS, newFakeProvider(),
		resolver.EphemeralStack{FS: withFS, Path: "s.yaml", Display: "s.yaml"})

	if got := planned(t, plan, definitions.CategoryAgent, "reviewer").StackName; got != "with[0]:local:s.yaml" {
		t.Errorf("reviewer StackName = %q, want the ephemeral stack's", got)
	}
	if got := diagKinds(plan, resolver.DiagPulledRequirement); len(got) != 1 {
		t.Errorf("pulled diagnostics = %v, want one", got)
	}
}

// A ref the provider has no pin for fails the resolve, naming the ephemeral
// stack and the URL that asked for it.
func TestAnUnpinnedRefInAnEphemeralStackFailsNamingStackAndURL(t *testing.T) {
	projectFS := makeMapFS(map[string]string{entryManifestPath: entryBody(nil, "")})
	url := "github.com/else/where.git/stacks/x.yaml@v9"
	withFS := makeMapFS(map[string]string{"s.yaml": stackBody([]string{url}, nil)})

	_, err := resolveWith(t, projectFS, newFakeProvider(),
		resolver.EphemeralStack{FS: withFS, Path: "s.yaml", Display: "kit/s.yaml"})
	if err == nil {
		t.Fatal("resolve succeeded, want the unpinned ref refused")
	}
	if !strings.Contains(err.Error(), `"kit/s.yaml"`) || !strings.Contains(err.Error(), url) {
		t.Errorf("error = %v, want it to name the stack and %s", err, url)
	}
}

// emptyStack is a stack that contributes nothing of its own.
const emptyStack = "skills: []\n"

// An ephemeral stack with no filesystem, a path naming no file, or a body
// that is not a stack fails the resolve, naming the stack as the person gave
// it.
func TestAnEphemeralStackThatCannotBeReadFailsNamingIt(t *testing.T) {
	projectFS := makeMapFS(map[string]string{entryManifestPath: entryBody(nil, "")})
	for name, tc := range map[string]struct {
		with resolver.EphemeralStack
		want string
	}{
		"no filesystem": {resolver.EphemeralStack{Path: "s.yaml", Display: "kit/s.yaml"}, "nil FS"},
		"the root":      {resolver.EphemeralStack{FS: makeMapFS(nil), Path: ".", Display: "kit/s.yaml"}, "not a file inside its filesystem"},
		"not a stack": {resolver.EphemeralStack{
			FS: makeMapFS(map[string]string{"s.yaml": "skills: [unterminated\n"}), Path: "s.yaml", Display: "kit/s.yaml",
		}, "parse stack"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := resolveWith(t, projectFS, newFakeProvider(), tc.with)
			if err == nil {
				t.Fatal("resolve succeeded, want a failure")
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), `"kit/s.yaml"`) {
				t.Errorf("error = %v, want %q naming the stack", err, tc.want)
			}
		})
	}
}
