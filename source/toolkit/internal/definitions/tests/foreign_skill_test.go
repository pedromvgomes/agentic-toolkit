package tests

import (
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
)

func skillFS(body string) fstest.MapFS {
	return fstest.MapFS{"SKILL.md": {Data: []byte(body)}}
}

const tasteFrontmatter = `---
name: design-taste-frontend
description: >-
  A frontend skill.
hooks:
  Stop:
    - hooks:
        - type: command
          command: 'node gate.mjs'
          timeout: 600
---

body
`

const penpotFrontmatter = `---
name: penpot-build-screen
description: "Design screens."
disable-model-invocation: false
version: 0.6.0
audiences: [product-designer]
mode-default: review
requires:
  - shared/penpot-mcp-tool-reference.md
  - shared/tokens-schema.json
---

body
`

func foreignKeyNames(s *definitions.Skill) []string {
	var out []string
	for _, kv := range s.Foreign {
		out = append(out, kv.Key.(string))
	}
	return out
}

func TestAStrictSkillRefusesFrontmatterItDoesNotModel(t *testing.T) {
	for name, body := range map[string]string{"taste": tasteFrontmatter, "penpot": penpotFrontmatter} {
		_, err := definitions.ParseBundle(skillFS(body), definitions.CategorySkill, "dir")
		if !definitions.IsKind(err, definitions.ErrUnknownField) && !definitions.IsKind(err, definitions.ErrInvalidName) {
			t.Errorf("%s: err = %v, want a strict-parse refusal", name, err)
		}
	}
}

func TestAForeignSkillKeepsEveryUnmodelledKeyInOrder(t *testing.T) {
	def, err := definitions.ParseForeignSkill(skillFS(penpotFrontmatter), "penpot-build-screen")
	if err != nil {
		t.Fatal(err)
	}
	s := def.(*definitions.Skill)
	want := []string{"disable-model-invocation", "version", "audiences", "mode-default", "requires"}
	if got := foreignKeyNames(s); !reflect.DeepEqual(got, want) {
		t.Errorf("foreign keys = %v, want %v", got, want)
	}
	if s.Description != "Design screens." || s.Body == "" {
		t.Errorf("modelled fields lost: %+v", s)
	}
	if len(s.Requires) != 0 {
		t.Errorf("requires was read as definition references: %v", s.Requires)
	}
	reqs := s.Foreign[4].Value.([]any)
	if len(reqs) != 2 || reqs[0] != "shared/penpot-mcp-tool-reference.md" {
		t.Errorf("requires value = %#v", s.Foreign[4].Value)
	}
}

func TestAForeignSkillKeepsNestedStructure(t *testing.T) {
	def, err := definitions.ParseForeignSkill(skillFS(tasteFrontmatter), "taste-skill")
	if err != nil {
		t.Fatal(err)
	}
	s := def.(*definitions.Skill)
	if s.Name != "design-taste-frontend" {
		t.Errorf("name = %q, want the declared name", s.Name)
	}
	if got := foreignKeyNames(s); !reflect.DeepEqual(got, []string{"hooks"}) {
		t.Errorf("foreign keys = %v", got)
	}
}

func TestAForeignSkillStillValidatesItsModelledFields(t *testing.T) {
	cases := map[string]string{
		"no description":   "---\nname: x\nhooks: {}\n---\nb\n",
		"unknown platform": "---\nname: x\ndescription: d\nplatforms: [nope]\n---\nb\n",
		"bad extension":    "---\nname: x\ndescription: d\nextensions:\n  claude:\n    bogus: 1\n---\nb\n",
		"no frontmatter":   "body only\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := definitions.ParseForeignSkill(skillFS(body), "x"); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestAForeignSkillWithoutNameTakesItsDirectoryName(t *testing.T) {
	def, err := definitions.ParseForeignSkill(skillFS("---\ndescription: d\nx: 1\n---\nb\n"), "dir-name")
	if err != nil {
		t.Fatal(err)
	}
	if def.GetCommon().Name != "dir-name" {
		t.Errorf("name = %q", def.GetCommon().Name)
	}
}

func TestAForeignSkillWithEmptyFrontmatterFailsOnWhatIsMissing(t *testing.T) {
	_, err := definitions.ParseForeignSkill(skillFS("---\n---\nb\n"), "x")
	if !definitions.IsKind(err, definitions.ErrMissingRequired) {
		t.Fatalf("want a missing-required error, got %v", err)
	}
}
