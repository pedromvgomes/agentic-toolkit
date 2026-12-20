// Package collector receives Claude Code's OpenTelemetry export and maps its
// api_request events to usage rows.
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
	timestamp        time.Time
	accountUUID      string
	userEmail        string
	organizationUUID string
	agentName        string
	agentID          string
	skill            string
	harnessVersion   string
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
			LogRecords []struct {
				TimeUnixNano json.Number     `json:"timeUnixNano"`
				Attributes   []otlpAttribute `json:"attributes"`
			} `json:"logRecords"`
		} `json:"scopeLogs"`
	} `json:"resourceLogs"`
}

type otlpAttribute struct {
	Key   string `json:"key"`
	Value struct {
		StringValue string      `json:"stringValue"`
		IntValue    json.Number `json:"intValue"`
	} `json:"value"`
}

// parseLogs maps the api_request records of an OTLP JSON
// ExportLogsServiceRequest body to events and counts every other record as
// ignored. A record without a request id or a session id cannot be keyed or
// attributed and is ignored too.
func parseLogs(body []byte) (events []apiRequest, ignored int, err error) {
	var logs otlpLogs
	if err := json.Unmarshal(body, &logs); err != nil {
		return nil, 0, fmt.Errorf("parse OTLP logs: %w", err)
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
				var e apiRequest
				var name string
				for _, a := range lr.Attributes {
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
					case "skill.name":
						e.skill = v.StringValue
					}
				}
				if name != apiRequestEvent || e.requestID == "" || e.sessionID == "" {
					ignored++
					continue
				}
				if e.timestamp.IsZero() {
					if ns, err := strconv.ParseInt(lr.TimeUnixNano.String(), 10, 64); err == nil {
						e.timestamp = time.Unix(0, ns)
					}
				}
				e.harnessVersion = version
				events = append(events, e)
			}
		}
	}
	return events, ignored, nil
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
// Skill is the event's skill.name, nil when the prompt has no active skill.
// Parent skill and parent prompt are not known from the event and stay nil.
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
