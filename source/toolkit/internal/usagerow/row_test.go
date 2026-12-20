package usagerow

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// batchSchema is the ingest contract's batch schema, which lives outside the
// Go module so the Worker's tests read the same file.
var batchSchema = filepath.Join("..", "..", "..", "..", "contracts", "usage-ingest", "v1", "batch.schema.json")

func compileBatch(t *testing.T) *jsonschema.Schema {
	t.Helper()
	raw, err := os.ReadFile(batchSchema)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	if err := c.AddResource("batch.schema.json", doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("batch.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func ptr(s string) *string { return &s }

func TestARowSerialisesAsTheContractsRow(t *testing.T) {
	schema := compileBatch(t)
	at := time.Date(2026, 5, 1, 12, 30, 0, 0, time.UTC)
	full := Row{
		RequestID: "req_1", SessionID: "sess-1",
		ParentSessionID: ptr("sess-0"), PromptID: ptr("p-1"), ParentPromptID: ptr("p-0"),
		Skill: ptr("review"), ParentSkill: ptr("plan"), AgentName: ptr("explorer"), AgentID: ptr("a-1"),
		Harness: Harness, HarnessVersion: "2.1.0", AgtkVersion: "0.34.0",
		Timestamp: at, Model: "claude-opus-5-5",
		InputTokens: 1, OutputTokens: 2, CacheReadTokens: 3, CacheWriteTokens: 4,
		MonitoringEnvironment: "LOCAL", Project: ptr("p"), Repo: ptr("o/r"),
		AccountUUID: ptr("acct"), OrganizationUUID: ptr("org"), UserEmail: ptr("me@example.com"),
	}
	nulls := Row{RequestID: "req_2", SessionID: "sess-1", Harness: Harness, Timestamp: at, MonitoringEnvironment: "GHA"}
	for name, r := range map[string]Row{"every field set": full, "every nullable field nil": nulls} {
		body, err := json.Marshal(map[string]any{"schema_version": 1, "rows": []Row{r}})
		if err != nil {
			t.Fatal(err)
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(doc); err != nil {
			t.Errorf("%s: %s does not satisfy the contract: %v", name, body, err)
		}
	}
}
