package tests

import (
	"reflect"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

const foreignSkillBody = `---
name: declared-name
description: A third party skill.
version: 0.6.0
requires:
  - shared/tools.md
hooks:
  Stop:
    - hooks:
        - type: command
          command: node gate.mjs
---

body
`

func findPlanned(plan *resolver.Plan, cat definitions.Category, name string) *resolver.PlannedDefinition {
	for i, d := range plan.Definitions {
		if d.Category == cat && d.Name == name {
			return &plan.Definitions[i]
		}
	}
	return nil
}

func foreignKeys(d *resolver.PlannedDefinition) []string {
	var keys []string
	for _, kv := range d.Definition.(*definitions.Skill).Foreign {
		keys = append(keys, kv.Key.(string))
	}
	return keys
}

// A skill imported by URL is keyed by its declared name, not by the
// directory it sits in, and its unmodelled frontmatter keys survive —
// `requires` included, which is never read as a definition reference.
func TestAURLSkillIsKeyedByItsDeclaredNameAndKeepsForeignKeys(t *testing.T) {
	remote := makeMapFS(map[string]string{
		"skills/dir-name/SKILL.md": foreignSkillBody,
		"skills/shared/tools.md":   "x",
	})
	entryFS := withEntryManifest(map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"skills": {"github.com/o/r.git/skills/dir-name"},
		}),
	})
	plan, err := resolveEntry(t, entryFS, newFakeProvider().register("github.com/o/r.git", "", remote))
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if findPlanned(plan, definitions.CategorySkill, "dir-name") != nil {
		t.Error("the skill was keyed by its directory")
	}
	d := findPlanned(plan, definitions.CategorySkill, "declared-name")
	if d == nil {
		t.Fatalf("declared-name missing: %+v", plan.Definitions)
	}
	if got, want := foreignKeys(d), []string{"version", "requires", "hooks"}; !reflect.DeepEqual(got, want) {
		t.Errorf("foreign keys = %v, want %v", got, want)
	}
	if len(d.Definition.GetCommon().Requires) != 0 {
		t.Errorf("a URL skill's requires was read as definition references: %v", d.Definition.GetCommon().Requires)
	}
	for _, diag := range plan.Diagnostics {
		if diag.Kind == resolver.DiagUnresolvedRequirement || diag.Kind == resolver.DiagPulledRequirement {
			t.Errorf("requirement diagnostic for a foreign skill: %s", diag.Message)
		}
	}
}

// Two stacks that import skills under the same declared name collide on
// that name, whatever their directories are called; the later entry wins.
func TestURLSkillsCollideOnTheirDeclaredName(t *testing.T) {
	remoteA := makeMapFS(map[string]string{"skills/one/SKILL.md": "---\nname: shared-name\ndescription: from A\n---\n\nbody\n"})
	remoteB := makeMapFS(map[string]string{"skills/two/SKILL.md": "---\nname: shared-name\ndescription: from B\n---\n\nbody\n"})
	entryFS := withEntryManifest(map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"skills": {"github.com/o/a.git/skills/one", "github.com/o/b.git/skills/two"},
		}),
	})
	provider := newFakeProvider().
		register("github.com/o/a.git", "", remoteA).
		register("github.com/o/b.git", "", remoteB)
	plan, err := resolveEntry(t, entryFS, provider)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	var found int
	for _, d := range plan.Definitions {
		if d.Category == definitions.CategorySkill {
			found++
			if d.Definition.GetCommon().Description != "from B" {
				t.Errorf("winner = %q, want the later entry", d.Definition.GetCommon().Description)
			}
		}
	}
	if found != 1 {
		t.Errorf("skills in plan = %d, want 1", found)
	}
	var overrides int
	for _, diag := range plan.Diagnostics {
		if diag.Kind == resolver.DiagOverride && diag.Name == "shared-name" {
			overrides++
		}
	}
	if overrides != 1 {
		t.Errorf("override diagnostics for shared-name = %d, want 1", overrides)
	}
}

// A local skill still has to carry its directory's name, and an unknown
// frontmatter key is still an error.
func TestALocalSkillStaysStrict(t *testing.T) {
	for name, body := range map[string]string{
		"name mismatch": "---\nname: other\ndescription: d\n---\n\nbody\n",
		"unknown key":   "---\ndescription: d\nhooks: {}\n---\n\nbody\n",
	} {
		t.Run(name, func(t *testing.T) {
			entryFS := withEntryManifest(map[string]string{
				"stack.yaml":                        stackBody(nil, map[string][]string{"skills": {"local"}}),
				"definitions/skills/local/SKILL.md": body,
			})
			if _, err := resolveEntry(t, entryFS, newFakeProvider()); err == nil {
				t.Fatal("expected a strict parse error")
			}
		})
	}
}

// An entry's actions reach the plan together with the repository they read
// from, so a skill imported by URL copies from the repo at its pinned
// commit rather than from its own subdirectory.
func TestEntryActionsReachThePlanWithTheirRepository(t *testing.T) {
	remote := makeMapFS(map[string]string{
		"skills/s/SKILL.md": "---\nname: s\ndescription: d\n---\n\nbody\n",
		"shared/a.md":       "a",
	})
	entryFS := withEntryManifest(map[string]string{
		"stack.yaml": "skills:\n  - ref: github.com/o/r.git/skills/s\n    actions:\n      - copy: { from: $SOURCE/shared, to: $TARGET/shared }\n",
	})
	plan, err := resolveEntry(t, entryFS, newFakeProvider().register("github.com/o/r.git", "", remote))
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	d := findPlanned(plan, definitions.CategorySkill, "s")
	if d == nil {
		t.Fatalf("skill missing: %+v", plan.Definitions)
	}
	want := []stack.Action{{Copy: &stack.CopyAction{From: "shared", To: "shared"}}}
	if !reflect.DeepEqual(d.Actions, want) {
		t.Errorf("actions = %+v, want %+v", d.Actions, want)
	}
	if d.RepoFS == nil {
		t.Fatal("no RepoFS")
	}
	if _, err := d.RepoFS.Open("shared/a.md"); err != nil {
		t.Errorf("RepoFS does not hold the repo root: %v", err)
	}
}
