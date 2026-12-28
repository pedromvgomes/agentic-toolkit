// Package sessionreg is the client of the Collector's loopback port: it asks who
// listens there, registers a session and reports a submitted prompt. It holds
// the parts of that wire format both ends name. It sends no credential and
// prints nothing.
package sessionreg

import "time"

// IdentityName is the daemon value GET /v1/identity reports, which tells a
// client that the process on the port is the Collector.
const IdentityName = "agtk-collector"

// RegistrationBody is the JSON a client posts to register a session.
type RegistrationBody struct {
	SessionID             string `json:"session_id"`
	ParentSessionID       string `json:"parent_session_id"`
	Cwd                   string `json:"cwd"`
	MonitoringEnvironment string `json:"monitoring_environment"`
	Project               string `json:"project"`
	// Source is what `agtk session init` was run for: CLAUDE, GHA or SHELL. It
	// is empty for a session agtk starts itself.
	Source string `json:"source,omitempty"`
	// AwaitParent asks for the session's rows to carry the prompt and skill
	// its parent was in at StartedAt. A later registration without it undoes that
	// only when it names another parent.
	AwaitParent bool `json:"await_parent,omitempty"`
	// StartedAt is when the work the session is part of started, which can be
	// minutes before the session does. The Collector takes the time it receives
	// the registration when this is zero or later than that.
	StartedAt time.Time `json:"started_at,omitzero"`
}

// PromptBody is the JSON a client posts when a prompt is submitted. ToolUseID is
// set only when Claude Code wrote the prompt because work left in the background
// finished: it is the tool call that started that work.
type PromptBody struct {
	SessionID string `json:"session_id"`
	PromptID  string `json:"prompt_id"`
	ToolUseID string `json:"tool_use_id"`
}
