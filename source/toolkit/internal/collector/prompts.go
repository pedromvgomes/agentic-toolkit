package collector

import (
	"encoding/json"
	"net/http"

	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
)

// handlePrompts records a submitted prompt of a registered session. A session nobody
// registered is answered the same and nothing is recorded.
func (s *Server) handlePrompts(w http.ResponseWriter, r *http.Request) {
	raw, ok := readBody(w, r, maxRegistration)
	if !ok {
		return
	}
	var b sessionreg.PromptBody
	if err := json.Unmarshal(raw, &b); err != nil || b.SessionID == "" || b.PromptID == "" {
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
		s.labels.reportPrompt(b.SessionID, b.PromptID, b.ToolUseID, now)
	}
	w.WriteHeader(http.StatusNoContent)
}
