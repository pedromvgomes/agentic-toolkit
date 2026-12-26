package collector

import (
	"encoding/json"
	"net/http"
)

// promptBody is the JSON a client posts to report a wake-up: the prompt Claude
// Code wrote when work left in the background finished, and the tool call that
// started that work.
type promptBody struct {
	SessionID string `json:"session_id"`
	PromptID  string `json:"prompt_id"`
	ToolUseID string `json:"tool_use_id"`
}

// handlePrompts records a wake-up of a registered session. A session nobody
// registered is answered the same and nothing is recorded.
func (s *Server) handlePrompts(w http.ResponseWriter, r *http.Request) {
	raw, ok := readBody(w, r, maxRegistration)
	if !ok {
		return
	}
	var b promptBody
	if err := json.Unmarshal(raw, &b); err != nil || b.SessionID == "" || b.PromptID == "" || b.ToolUseID == "" {
		http.Error(w, "invalid prompt", http.StatusBadRequest)
		return
	}
	now := s.now()
	seen, err := s.store.SeeSessions([]string{b.SessionID}, now)
	if err != nil {
		http.Error(w, "session table unreadable", http.StatusInternalServerError)
		return
	}
	if _, ok := seen[b.SessionID]; ok {
		s.labels.wakeUp(b.SessionID, b.PromptID, b.ToolUseID, now)
	}
	w.WriteHeader(http.StatusNoContent)
}
