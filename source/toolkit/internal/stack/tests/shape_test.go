package tests

import (
	"strings"
	"testing"

	"github.com/goccy/go-yaml"

	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

func TestHasStackShapeJudgesADocumentByItsTopLevelKeys(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		ok     bool
		reason string
	}{
		{"extends", "extends:\n  - ./base.yaml\n", true, ""},
		{"extends beside keys no Stack declares", "extends:\n  - ./base.yaml\nkind: Role\n", true, ""},
		{"a category", "skills:\n  - foo\n", true, ""},
		{"a category with root and description", "description: d\nroot: ./catalog\nrules:\n  - r\n", true, ""},
		{"root with a category missing its s", "root: ./catalog\nskill:\n  - foo\n", true, ""},
		{"root with a category in another case", "root: ./catalog\nSkills:\n  - foo\n", true, ""},
		{"a near-miss category without root", "skill:\n  - foo\n", false, "has keys outside a Stack: skill"},
		{"a Kubernetes Role", "apiVersion: rbac.authorization.k8s.io/v1\nkind: Role\nmetadata:\n  name: reader\nrules:\n  - apiGroups: [\"\"]\n", false, "has keys outside a Stack: apiVersion, kind, metadata"},
		{"an Ansible playbook", "- hosts: all\n  tasks: []\n", false, "not a map"},
		{"a scalar", "just text\n", false, "not a map"},
		{"root and description alone", "description: d\nroot: ./catalog\n", false, "no category or extends key"},
		{"an empty map", "{}\n", false, "no category or extends key"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var doc any
			if err := yaml.Unmarshal([]byte(c.body), &doc); err != nil {
				t.Fatalf("fixture does not parse: %v", err)
			}
			ok, reason := stack.HasStackShape(doc)
			if ok != c.ok {
				t.Errorf("HasStackShape = %v, want %v (reason %q)", ok, c.ok, reason)
			}
			if !strings.HasPrefix(reason, c.reason) || (c.reason == "" && reason != "") {
				t.Errorf("reason = %q, want %q", reason, c.reason)
			}
		})
	}
}

func TestHasStackShapeAcceptsAMapWithNonStringKeys(t *testing.T) {
	ok, _ := stack.HasStackShape(map[any]any{"skills": []any{"foo"}})
	if !ok {
		t.Error("a map keyed by any is not judged by its keys")
	}
	ok, reason := stack.HasStackShape(map[any]any{1: "x", "skills": []any{"foo"}})
	if ok || reason != "has keys outside a Stack: 1" {
		t.Errorf("HasStackShape = %v, %q; want false naming the key", ok, reason)
	}
}
