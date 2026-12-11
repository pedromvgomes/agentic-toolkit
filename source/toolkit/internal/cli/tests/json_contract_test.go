package tests

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"
)

// decodeObject parses a command's --json stdout as one JSON object.
func decodeObject(t *testing.T, res binaryResult) map[string]any {
	t.Helper()
	if res.Code != 0 {
		t.Fatalf("exited %d: %s", res.Code, res.Stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(res.Stdout), &got); err != nil {
		t.Fatalf("stdout is not a JSON object: %v\n%s", err, res.Stdout)
	}
	return got
}

func requireKeys(t *testing.T, what string, got map[string]any, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, ok := got[key]; !ok {
			have := make([]string, 0, len(got))
			for k := range got {
				have = append(have, k)
			}
			sort.Strings(have)
			t.Errorf("%s has no %q (has %v)", what, key, have)
		}
	}
}

func TestMemoryStatsJSONShape(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	got := decodeObject(t, runBinaryIn(t, work, "", "memory", "stats", "--json"))

	requireKeys(t, "memory stats --json", got, "version", "root", "project_root", "notes")
	if got["version"] != float64(1) {
		t.Errorf("version = %v, want 1", got["version"])
	}
	if got["root"] != ".agentic-toolkit/memory" {
		t.Errorf("root = %v, want the default store .agentic-toolkit/memory", got["root"])
	}
	if got["notes"] != float64(0) {
		t.Errorf("notes = %v, want 0 for a store with none", got["notes"])
	}
}

func TestCodeReviewPanelsJSONShape(t *testing.T) {
	work := gitProject(t, map[string]string{"main.go": "package main\n"})
	got := decodeObject(t, runBinaryIn(t, work, "", "code-review", "panels", "--json", "--base", "main"))

	requireKeys(t, "code-review panels --json", got, "version", "manifest", "context", "panels")
	if got["version"] != float64(1) {
		t.Errorf("version = %v, want 1", got["version"])
	}
	panels, ok := got["panels"].([]any)
	if !ok || len(panels) == 0 {
		t.Fatalf("panels = %#v, want a non-empty list", got["panels"])
	}
	for _, p := range panels {
		panel, ok := p.(map[string]any)
		if !ok {
			t.Fatalf("a panel is %#v, want an object", p)
		}
		requireKeys(t, "a panel", panel, "name", "description", "reviewers", "quorum", "runs", "default_for")
	}
}

func TestBacklogLabelsJSONShape(t *testing.T) {
	res := runBinary(t, "backlog", "labels", "--json")
	if res.Code != 0 {
		t.Fatalf("exited %d: %s", res.Code, res.Stderr)
	}
	var labels []map[string]any
	if err := json.Unmarshal([]byte(res.Stdout), &labels); err != nil {
		t.Fatalf("stdout is not a JSON list of objects: %v\n%s", err, res.Stdout)
	}
	if len(labels) == 0 {
		t.Fatal("no labels")
	}
	for _, label := range labels {
		requireKeys(t, "a label", label, "name", "color", "description")
	}
}

func TestBacklogLabelsRetiredJSONShape(t *testing.T) {
	res := runBinary(t, "backlog", "labels", "--retired", "--json")
	if res.Code != 0 {
		t.Fatalf("exited %d: %s", res.Code, res.Stderr)
	}
	var retired []map[string]any
	if err := json.Unmarshal([]byte(res.Stdout), &retired); err != nil {
		t.Fatalf("stdout is not a JSON list of objects: %v\n%s", err, res.Stdout)
	}
	if len(retired) == 0 {
		t.Fatal("no retired labels")
	}
	for _, label := range retired {
		requireKeys(t, "a retired label", label, "name", "replaced_by")
	}
}

// workflow show --json is the one output that carries a schema of its own, and
// the keys that schema requires are the keys the output has.
func TestWorkflowShowJSONKeepsItsSchemaMarker(t *testing.T) {
	work := workflowRepo(t, map[string]string{
		".agentic-toolkit/manifest.yaml":                     "stacks: []\n",
		".agentic-toolkit/definitions/workflows/triage.yaml": workflowBody("triage", "Triage"),
	})
	got := decodeObject(t, runBinaryIn(t, work, "", "workflow", "show", "triage", "--json"))
	requireKeys(t, "workflow show --json", got, "version", "id", "name", "source", "definition")
	if got["version"] != float64(1) {
		t.Errorf("version = %v, want 1", got["version"])
	}

	schema := decodeObject(t, runBinary(t, "workflow", "schema"))
	required, _ := schema["required"].([]any)
	for _, key := range required {
		name, _ := key.(string)
		if _, ok := got[name]; !ok {
			t.Errorf("the schema requires %q and the output has none", name)
		}
	}
	if !strings.HasPrefix(schema["$id"].(string), "https://") {
		t.Errorf("the schema has no $id: %v", schema["$id"])
	}
}
