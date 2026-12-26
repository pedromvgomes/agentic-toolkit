package collector

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
)

func TestParseLogsMapsOnlyAPIRequests(t *testing.T) {
	body, err := os.ReadFile("testdata/mixed.json")
	if err != nil {
		t.Fatal(err)
	}
	events, _, ignored, err := parseLogs(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || ignored != 2 {
		t.Fatalf("events=%d ignored=%d, want 2 and 2", len(events), ignored)
	}

	project, repo, parent := "proj", "o/r", "parent-sess"
	reg := registration{project: &project, repo: &repo, parentSessionID: &parent, monitoringEnvironment: "LOCAL"}
	got := events[0].row(reg, "0.9.0")

	s := func(v string) *string { return &v }
	want := usagerow.Row{
		RequestID: "req_1", SessionID: "sess-1", ParentSessionID: &parent,
		PromptID: s("prompt-1"), AgentName: s("probe-agent"), AgentID: s("agent-1"),
		Harness: usagerow.Harness, HarnessVersion: "2.1.348", AgtkVersion: "0.9.0",
		Timestamp:   time.Date(2026, 12, 16, 10, 20, 30, 123000000, time.UTC),
		Model:       "claude-haiku-4-5-20251001",
		InputTokens: 11, OutputTokens: 22, CacheReadTokens: 33, CacheWriteTokens: 44,
		MonitoringEnvironment: "LOCAL", Project: &project, Repo: &repo,
		AccountUUID: s("acct-1"), OrganizationUUID: s("org-1"), UserEmail: s("a@example.com"),
	}
	gj, _ := json.Marshal(got)
	wj, _ := json.Marshal(want)
	if string(gj) != string(wj) {
		t.Errorf("row mismatch\n got %s\nwant %s", gj, wj)
	}

	// An event without the optional attributes leaves them null, and takes
	// its timestamp from the record.
	second := events[1].row(registration{monitoringEnvironment: "GHA"}, "0.9.0")
	if second.PromptID != nil || second.AgentName != nil || second.AccountUUID != nil || second.Skill != nil {
		t.Errorf("absent attributes must be nil: %+v", second)
	}
	if second.InputTokens != 5 || second.Timestamp.UnixNano() != 1797000001000000000 {
		t.Errorf("second row: %+v", second)
	}
}

func TestParseLogsDropsEveryAttributeOutsideTheAllowlist(t *testing.T) {
	forbidden := []string{"prompt", "tool_input", "tool_parameters", "file_contents", "cwd", "tool_name", "user.id", "user.account_id", "client_request_id"}
	var attrs []string
	attrs = append(attrs,
		`{"key":"event.name","value":{"stringValue":"api_request"}}`,
		`{"key":"request_id","value":{"stringValue":"req_x"}}`,
		`{"key":"session.id","value":{"stringValue":"sess_x"}}`)
	for _, k := range forbidden {
		attrs = append(attrs, `{"key":"`+k+`","value":{"stringValue":"SECRET-`+k+`"}}`)
	}
	body := `{"resourceLogs":[{"resource":{"attributes":[{"key":"host.name","value":{"stringValue":"SECRET-host"}},{"key":"working_dir","value":{"stringValue":"SECRET-resource"}}]},"scopeLogs":[{"logRecords":[{"attributes":[` +
		strings.Join(attrs, ",") + `]}]}]}]}`

	events, _, _, err := parseLogs([]byte(body))
	if err != nil || len(events) != 1 {
		t.Fatalf("events=%d err=%v", len(events), err)
	}
	out, err := json.Marshal(events[0].row(registration{monitoringEnvironment: "LOCAL"}, "v"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "SECRET") {
		t.Errorf("a forbidden value reached the row: %s", out)
	}
}

func TestParseLogsKeepsSkillNameOnlyWhenPresent(t *testing.T) {
	record := func(extra string) string {
		return `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"attributes":[` +
			`{"key":"event.name","value":{"stringValue":"api_request"}},` +
			`{"key":"request_id","value":{"stringValue":"req_s"}},` +
			`{"key":"session.id","value":{"stringValue":"sess_s"}}` + extra + `]}]}]}]}`
	}
	with, _, _, err := parseLogs([]byte(record(`,{"key":"skill.name","value":{"stringValue":"review"}}`)))
	if err != nil || len(with) != 1 {
		t.Fatalf("events=%d err=%v", len(with), err)
	}
	if got := with[0].row(registration{}, "v").Skill; got == nil || *got != "review" {
		t.Errorf("skill = %v, want review", got)
	}
	without, _, _, err := parseLogs([]byte(record("")))
	if err != nil || len(without) != 1 {
		t.Fatalf("events=%d err=%v", len(without), err)
	}
	if got := without[0].row(registration{}, "v").Skill; got != nil {
		t.Errorf("skill = %q, want nil", *got)
	}
}

func TestParseLogsReadsAnUnreadableTokenCountAsZero(t *testing.T) {
	body := `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"attributes":[` +
		`{"key":"event.name","value":{"stringValue":"api_request"}},` +
		`{"key":"request_id","value":{"stringValue":"req_c"}},` +
		`{"key":"session.id","value":{"stringValue":"sess_c"}},` +
		`{"key":"input_tokens","value":{"intValue":1.5}},` +
		`{"key":"output_tokens","value":{"stringValue":"9"}},` +
		`{"key":"cache_read_tokens","value":{"intValue":"99999999999999999999"}},` +
		`{"key":"cache_creation_tokens","value":{"intValue":"4"}}]}]}]}]}`
	events, _, _, err := parseLogs([]byte(body))
	if err != nil || len(events) != 1 {
		t.Fatalf("events=%d err=%v", len(events), err)
	}
	row := events[0].row(registration{}, "v")
	if row.InputTokens != 0 || row.OutputTokens != 0 || row.CacheReadTokens != 0 || row.CacheWriteTokens != 4 {
		t.Errorf("token counts %d %d %d %d, want 0 0 0 4", row.InputTokens, row.OutputTokens, row.CacheReadTokens, row.CacheWriteTokens)
	}
}

func TestParseLogsRejectsMalformedJSON(t *testing.T) {
	events, observations, ignored, err := parseLogs([]byte(`{"resourceLogs":[`))
	if err == nil {
		t.Error("malformed JSON returned no error")
	}
	if events != nil || observations != nil || ignored != 0 {
		t.Errorf("malformed JSON returned events=%d ignored=%d, want none", len(events), ignored)
	}
}

// logRecord is one OTLP log record with the given attributes, each a JSON
// attribute object.
func logRecord(timeUnixNano string, attrs ...string) string {
	return `{"timeUnixNano":"` + timeUnixNano + `","attributes":[` + strings.Join(attrs, ",") + `]}`
}

func str(key, value string) string {
	return `{"key":"` + key + `","value":{"stringValue":"` + value + `"}}`
}

func logsBody(records ...string) []byte {
	return []byte(`{"resourceLogs":[{"scopeLogs":[{"logRecords":[` + strings.Join(records, ",") + `]}]}]}`)
}

func TestParseLogsObservesPromptSkillAndToolEvents(t *testing.T) {
	record := func(name, sequence string) string {
		attrs := []string{
			str("event.name", name),
			str("session.id", "sess"),
			str("prompt.id", "prompt"),
			str("event.timestamp", "2026-12-20T09:00:00.5Z"),
			`{"key":"event.sequence","value":{"intValue":` + sequence + `}}`,
			str("skill.name", "review"),
			str("tool_use_id", "toolu"),
			str("agent_id", "agent"),
			str("parent_agent_id", "starter"),
		}
		for _, k := range []string{"prompt", "prompt_text", "tool_input", "tool_parameters"} {
			attrs = append(attrs, str(k, "SECRET-"+k))
		}
		return logRecord("1", attrs...)
	}
	events, observations, ignored, err := parseLogs(logsBody(
		record("user_prompt", `0`),
		record("skill_activated", `"1"`),
		record("tool_decision", `2`),
		record("tool_result", `"3"`),
		record("subagent_completed", `4`),
	))
	if err != nil || len(events) != 0 || ignored != 0 {
		t.Fatalf("events=%d ignored=%d err=%v", len(events), ignored, err)
	}
	at := time.Date(2026, 12, 20, 9, 0, 0, 500000000, time.UTC)
	base := func(kind string, sequence int64) observation {
		return observation{kind: kind, sessionID: "sess", promptID: "prompt", timestamp: at, sequence: sequence}
	}
	skill := base("skill_activated", 1)
	skill.skill, skill.agentID, skill.parentAgentID = "review", "agent", "starter"
	decision, result := base("tool_decision", 2), base("tool_result", 3)
	decision.toolUseID, decision.agentID, decision.parentAgentID = "toolu", "agent", "starter"
	result.toolUseID, result.agentID, result.parentAgentID = "toolu", "agent", "starter"
	completed := base("subagent_completed", 4)
	completed.agentID = "agent"
	want := []observation{base("user_prompt", 0), skill, decision, result, completed}
	if !slices.Equal(observations, want) {
		t.Errorf("observations\n got %+v\nwant %+v", observations, want)
	}
	if out := fmt.Sprintf("%+v", observations); strings.Contains(out, "SECRET") {
		t.Errorf("a forbidden value reached an observation: %s", out)
	}
}

func TestParseLogsReadsTheCustomSkillPlaceholderAsNoSkill(t *testing.T) {
	_, observations, ignored, err := parseLogs(logsBody(logRecord("1797000001000000000",
		str("event.name", "skill_activated"),
		str("session.id", "sess"),
		str("prompt.id", "prompt"),
		str("skill.name", "custom_skill"))))
	if err != nil || len(observations) != 1 || ignored != 0 {
		t.Fatalf("observations=%d ignored=%d err=%v", len(observations), ignored, err)
	}
	// A record without event.timestamp takes the record's own time.
	if o := observations[0]; o.skill != "" || o.timestamp.UnixNano() != 1797000001000000000 {
		t.Errorf("observation = %+v", o)
	}
}

func TestParseLogsIgnoresAnObservedEventItCannotPlace(t *testing.T) {
	var records []string
	for _, name := range []string{"user_prompt", "skill_activated", "tool_decision", "tool_result", "subagent_completed"} {
		records = append(records,
			logRecord("1", str("event.name", name), str("prompt.id", "prompt")),
			logRecord("1", str("event.name", name), str("session.id", "sess")))
	}
	_, observations, ignored, err := parseLogs(logsBody(records...))
	if err != nil || len(observations) != 0 || ignored != len(records) {
		t.Errorf("observations=%d ignored=%d err=%v, want 0 and %d", len(observations), ignored, err, len(records))
	}
}

func TestParseLogsIgnoresAnAPIRequestWithoutARequestOrSessionID(t *testing.T) {
	events, _, ignored, err := parseLogs(logsBody(
		logRecord("1", str("event.name", "api_request"), str("request_id", "req")),
		logRecord("1", str("event.name", "api_request"), str("session.id", "sess"))))
	if err != nil || len(events) != 0 || ignored != 2 {
		t.Errorf("events=%d ignored=%d err=%v, want 0 and 2", len(events), ignored, err)
	}
}

func TestTheParentAgentIDIsReadAndNeverPartOfARow(t *testing.T) {
	events, _, _, err := parseLogs(logsBody(logRecord("1",
		str("event.name", "api_request"),
		str("request_id", "req"),
		str("session.id", "sess"),
		str("agent_id", "agent"),
		str("parent_agent_id", "starter"))))
	if err != nil || len(events) != 1 || events[0].parentAgentID != "starter" {
		t.Fatalf("events=%+v err=%v, want the parent starter", events, err)
	}
	out, err := json.Marshal(events[0].row(registration{}, "v"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "parent_agent_id") || strings.Contains(string(out), "starter") {
		t.Errorf("the parent agent id reached the row: %s", out)
	}
}

func TestParseLogsKeepsAnAPIRequestsSequence(t *testing.T) {
	events, _, _, err := parseLogs(logsBody(logRecord("1",
		str("event.name", "api_request"),
		str("request_id", "req"),
		str("session.id", "sess"),
		`{"key":"event.sequence","value":{"intValue":"12"}}`)))
	if err != nil || len(events) != 1 || events[0].sequence != 12 {
		t.Fatalf("events=%+v err=%v, want sequence 12", events, err)
	}
}

func TestAnAPIRequestBeganItsDurationBeforeItsTimestamp(t *testing.T) {
	ended := time.Unix(1797000001, 0)
	for name, tc := range map[string]struct {
		duration string
		ran      time.Duration
	}{
		"integer":         {`{"intValue":639}`, 639 * time.Millisecond},
		"integer string":  {`{"intValue":"639"}`, 639 * time.Millisecond},
		"absent":          {"", 0},
		"text":            {`{"stringValue":"639"}`, 0},
		"negative":        {`{"intValue":-5}`, 0},
		"the longest":     {`{"intValue":3600000}`, time.Hour},
		"too long":        {`{"intValue":3600001}`, 0},
		"overflows nanos": {`{"intValue":"9223372036854775807"}`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			attrs := []string{str("event.name", "api_request"), str("request_id", "req"), str("session.id", "sess")}
			if tc.duration != "" {
				attrs = append(attrs, `{"key":"duration_ms","value":`+tc.duration+`}`)
			}
			events, _, _, err := parseLogs(logsBody(logRecord("1797000001000000000", attrs...)))
			if err != nil || len(events) != 1 {
				t.Fatalf("events=%d err=%v", len(events), err)
			}
			if e := events[0]; !e.timestamp.Equal(ended) || !e.began.Equal(ended.Add(-tc.ran)) {
				t.Errorf("ended %v and began %v, want %v and %v before it", e.timestamp, e.began, ended, tc.ran)
			}
		})
	}
}
