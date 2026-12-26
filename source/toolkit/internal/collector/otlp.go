// Package collector receives Claude Code's OpenTelemetry export, maps its
// api_request events to usage rows and reads its prompt, skill, tool and
// subagent events as observations.
package collector

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
)

// apiRequestEvent is the event.name of the log records that become rows.
const apiRequestEvent = "api_request"

// The event.name of each log record that becomes an observation.
const (
	userPromptEvent        = "user_prompt"
	skillActivatedEvent    = "skill_activated"
	toolDecisionEvent      = "tool_decision"
	toolResultEvent        = "tool_result"
	subagentCompletedEvent = "subagent_completed"
)

// customSkill is the skill.name Claude Code writes on skill_activated in place
// of the real one without OTEL_LOG_TOOL_DETAILS=1.
const customSkill = "custom_skill"

// maxRequest is the longest an API request is believed to have run.
const maxRequest = time.Hour

// apiRequest holds the allowlisted fields of one api_request event and
// nothing else: every other attribute is discarded while the record is
// parsed, so no field outside the list can reach a row.
type apiRequest struct {
	requestID        string
	sessionID        string
	promptID         string
	model            string
	inputTokens      int64
	outputTokens     int64
	cacheReadTokens  int64
	cacheWriteTokens int64
	// timestamp is when the request ended.
	timestamp time.Time
	// began is when the request was sent: timestamp when the event does not say
	// how long it ran. It places the event's work and is never part of a row.
	began time.Time
	// sequence is event.sequence, which restarts at 0 when a session resumes.
	sequence         int64
	accountUUID      string
	userEmail        string
	organizationUUID string
	agentName        string
	agentID          string
	// parentAgentID places the event's work and is never part of a row.
	parentAgentID  string
	skill          string
	harnessVersion string
}

// observation holds what one prompt, skill, tool or subagent event, or one
// api_request event's sighting of an agent, says about where a session's work
// belongs.
// Every other attribute is discarded while the record is parsed, and an
// observation is never written to disk or sent.
type observation struct {
	// kind is the record's event.name.
	kind      string
	sessionID string
	promptID  string
	// timestamp is the event's, except for an api_request: that one is when the
	// request began.
	timestamp time.Time
	// sequence is event.sequence, which restarts at 0 when a session resumes.
	sequence int64
	// skill is set only for skill_activated, and empty when the name is unknown.
	skill string
	// toolUseID is set only for tool_decision and tool_result.
	toolUseID string
	// agentID is the subagent the event came from, empty for the main agent. It
	// is never set for user_prompt.
	agentID string
	// parentAgentID is the subagent that started agentID, empty when the main
	// agent did.
	parentAgentID string
}

// registration is what the caller knows about a session that the event does
// not carry.
type registration struct {
	project               *string
	repo                  *string
	parentSessionID       *string
	monitoringEnvironment string
}

type otlpLogs struct {
	ResourceLogs []struct {
		Resource struct {
			Attributes []otlpAttribute `json:"attributes"`
		} `json:"resource"`
		ScopeLogs []struct {
			LogRecords []otlpRecord `json:"logRecords"`
		} `json:"scopeLogs"`
	} `json:"resourceLogs"`
}

type otlpRecord struct {
	TimeUnixNano json.Number     `json:"timeUnixNano"`
	Attributes   []otlpAttribute `json:"attributes"`
}

type otlpAttribute struct {
	Key   string `json:"key"`
	Value struct {
		StringValue string      `json:"stringValue"`
		IntValue    json.Number `json:"intValue"`
	} `json:"value"`
}

// parseLogs maps the api_request records of an OTLP JSON
// ExportLogsServiceRequest body to events and its prompt, skill, tool and
// subagent records to observations, and counts every other record as ignored. An
// api_request without a request id or a session id cannot be keyed or
// attributed, and an observed record without a session id or a prompt id
// cannot be placed, so these are ignored too.
func parseLogs(body []byte) (events []apiRequest, observations []observation, ignored int, err error) {
	var logs otlpLogs
	if err := json.Unmarshal(body, &logs); err != nil {
		return nil, nil, 0, fmt.Errorf("parse OTLP logs: %w", err)
	}
	for _, rl := range logs.ResourceLogs {
		var version string
		for _, a := range rl.Resource.Attributes {
			if a.Key == "service.version" {
				version = a.Value.StringValue
			}
		}
		for _, sl := range rl.ScopeLogs {
			for _, lr := range sl.LogRecords {
				name, toolUseID, e := lr.read()
				switch name {
				case apiRequestEvent:
					if e.requestID == "" || e.sessionID == "" {
						ignored++
						continue
					}
					e.harnessVersion = version
					events = append(events, e)
				case userPromptEvent, skillActivatedEvent, toolDecisionEvent, toolResultEvent, subagentCompletedEvent:
					if e.sessionID == "" || e.promptID == "" {
						ignored++
						continue
					}
					o := observation{kind: name, sessionID: e.sessionID, promptID: e.promptID, timestamp: e.timestamp, sequence: e.sequence}
					switch name {
					case skillActivatedEvent:
						o.agentID, o.parentAgentID = e.agentID, e.parentAgentID
						if e.skill != customSkill {
							o.skill = e.skill
						}
					case subagentCompletedEvent:
						o.agentID = e.agentID
					case toolDecisionEvent, toolResultEvent:
						o.toolUseID, o.agentID, o.parentAgentID = toolUseID, e.agentID, e.parentAgentID
					}
					observations = append(observations, o)
				default:
					ignored++
				}
			}
		}
	}
	return events, observations, ignored, nil
}

// read returns the record's event.name, its tool_use_id and its allowlisted
// fields, and discards every other attribute. An event without a timestamp of
// its own takes the record's. began is the timestamp when the duration is
// negative or longer than maxRequest.
func (r otlpRecord) read() (name, toolUseID string, e apiRequest) {
	var durationMS int64
	for _, a := range r.Attributes {
		v := a.Value
		switch a.Key {
		case "event.name":
			name = v.StringValue
		case "request_id":
			e.requestID = v.StringValue
		case "session.id":
			e.sessionID = v.StringValue
		case "prompt.id":
			e.promptID = v.StringValue
		case "model":
			e.model = v.StringValue
		case "input_tokens":
			e.inputTokens = count(v.IntValue)
		case "output_tokens":
			e.outputTokens = count(v.IntValue)
		case "cache_read_tokens":
			e.cacheReadTokens = count(v.IntValue)
		case "cache_creation_tokens":
			e.cacheWriteTokens = count(v.IntValue)
		case "event.timestamp":
			e.timestamp, _ = time.Parse(time.RFC3339Nano, v.StringValue)
		case "user.account_uuid":
			e.accountUUID = v.StringValue
		case "user.email":
			e.userEmail = v.StringValue
		case "organization.id":
			e.organizationUUID = v.StringValue
		case "agent.name":
			e.agentName = v.StringValue
		case "agent_id":
			e.agentID = v.StringValue
		case "parent_agent_id":
			e.parentAgentID = v.StringValue
		case "skill.name":
			e.skill = v.StringValue
		case "event.sequence":
			e.sequence = count(v.IntValue)
		case "duration_ms":
			durationMS = max(0, count(v.IntValue))
		case "tool_use_id":
			toolUseID = v.StringValue
		}
	}
	if e.timestamp.IsZero() {
		if ns, err := strconv.ParseInt(r.TimeUnixNano.String(), 10, 64); err == nil {
			e.timestamp = time.Unix(0, ns)
		}
	}
	e.began = e.timestamp
	if durationMS <= maxRequest.Milliseconds() {
		e.began = e.timestamp.Add(-time.Duration(durationMS) * time.Millisecond)
	}
	return name, toolUseID, e
}

// count reads an OTLP intValue, which JSON encodes as a string or a number.
// An absent or unreadable count is zero.
func count(n json.Number) int64 {
	v, err := strconv.ParseInt(n.String(), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// row builds the usage row for the event under its session's registration.
// Prompt and skill are the ones the event holds, nil when empty. Parent skill
// and parent prompt are not known from the event and are nil; children stamps
// them.
func (e apiRequest) row(reg registration, agtkVersion string) usagerow.Row {
	return usagerow.Row{
		RequestID:             e.requestID,
		SessionID:             e.sessionID,
		ParentSessionID:       reg.parentSessionID,
		PromptID:              optional(e.promptID),
		AgentName:             optional(e.agentName),
		AgentID:               optional(e.agentID),
		Skill:                 optional(e.skill),
		Harness:               usagerow.Harness,
		HarnessVersion:        e.harnessVersion,
		AgtkVersion:           agtkVersion,
		Timestamp:             e.timestamp.UTC(),
		Model:                 e.model,
		InputTokens:           e.inputTokens,
		OutputTokens:          e.outputTokens,
		CacheReadTokens:       e.cacheReadTokens,
		CacheWriteTokens:      e.cacheWriteTokens,
		MonitoringEnvironment: reg.monitoringEnvironment,
		Project:               reg.project,
		Repo:                  reg.repo,
		AccountUUID:           optional(e.accountUUID),
		OrganizationUUID:      optional(e.organizationUUID),
		UserEmail:             optional(e.userEmail),
	}
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
