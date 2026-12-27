// Package usagerow declares the Usage row: one API request's token use, as
// the usage ingest contract (contracts/usage-ingest/v1/batch.schema.json)
// carries it. It holds counts and never a dollar amount, and nothing of the
// session's content or its working directory.
package usagerow

import "time"

// Harness is the value of Row.Harness for every row read from Claude Code.
const Harness = "claude-code"

// Row is one API request's token use, identified by RequestID. A nullable
// field that cannot be determined is nil and serialises as null, never as an
// empty string.
type Row struct {
	// RequestID is the API request's id; the row's key.
	RequestID string `json:"request_id"`
	SessionID string `json:"session_id"`
	// ParentSessionID is the session that started this one.
	ParentSessionID *string `json:"parent_session_id"`
	// PromptID is the prompt the request's work belongs to, which can differ from
	// the one in the harness's own records.
	PromptID *string `json:"prompt_id"`
	// ParentPromptID is the parent session's prompt when this session was
	// registered. It is nil too when the sender was not asked to wait for it.
	ParentPromptID *string `json:"parent_prompt_id"`
	// Skill is the skill of the request's work.
	Skill *string `json:"skill"`
	// ParentSkill is the skill active in ParentPromptID when this session was
	// registered. It is nil when ParentPromptID is, and when no skill with a
	// known name was active.
	ParentSkill *string `json:"parent_skill"`
	// AgentName is the subagent's name, nil on the main thread.
	AgentName      *string `json:"agent_name"`
	AgentID        *string `json:"agent_id"`
	Harness        string  `json:"harness"`
	HarnessVersion string  `json:"harness_version"`
	AgtkVersion    string  `json:"agtk_version"`
	// Timestamp is when the request was made, in UTC.
	Timestamp time.Time `json:"timestamp"`
	// Model is the full versioned model id the request reports.
	Model           string `json:"model"`
	InputTokens     int64  `json:"input_tokens"`
	OutputTokens    int64  `json:"output_tokens"`
	CacheReadTokens int64  `json:"cache_read_tokens"`
	// CacheWriteTokens counts tokens written to the prompt cache, at any
	// time-to-live.
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	// MonitoringEnvironment is where the session ran: one of the contract's
	// LOCAL, GHA, CLAUDE_CLOUD and AGENTIC_FACTORY.
	MonitoringEnvironment string `json:"monitoring_environment"`
	// Project is the grouping the rows are costed under.
	Project *string `json:"project"`
	// Repo is the origin remote's owner/name.
	Repo             *string `json:"repo"`
	AccountUUID      *string `json:"account_uuid"`
	OrganizationUUID *string `json:"organization_uuid"`
	UserEmail        *string `json:"user_email"`
}
