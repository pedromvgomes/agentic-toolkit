package collector

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usageidentity"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// maxRegistration bounds a registration body.
const maxRegistration = 64 << 10

// environments are the monitoring_environment values the ingest contract
// accepts.
var environments = []string{"LOCAL", "GHA", "CLAUDE_CLOUD", "AGENTIC_FACTORY"}

// registrationBody is the JSON a client posts to register a session.
type registrationBody struct {
	SessionID             string `json:"session_id"`
	ParentSessionID       string `json:"parent_session_id"`
	Cwd                   string `json:"cwd"`
	MonitoringEnvironment string `json:"monitoring_environment"`
	Project               string `json:"project"`
	// AwaitParent asks for the session's rows to carry the prompt and skill
	// its parent was in when the registration was received.
	AwaitParent bool `json:"await_parent"`
}

// handleSessions registers a session, replacing any registration under the
// same id. The Project and repo are resolved once, here; the working
// directory is used for that and kept nowhere.
func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	received := s.now()
	raw, ok := readBody(w, r, maxRegistration)
	if !ok {
		return
	}
	var b registrationBody
	if err := json.Unmarshal(raw, &b); err != nil || b.SessionID == "" || !slices.Contains(environments, b.MonitoringEnvironment) {
		http.Error(w, "invalid registration", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	if s.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.timeout)
		defer cancel()
	}
	// The daemon's own environment must never stamp a session, so the only
	// variable the lookup answers is the one the client sent.
	id := s.resolve(ctx, b.Cwd, func(key string) (string, bool) {
		if key == usageidentity.ProjectEnv && b.Project != "" {
			return b.Project, true
		}
		return "", false
	})
	sess := usagestate.Session{
		MonitoringEnvironment: b.MonitoringEnvironment,
		ParentSessionID:       b.ParentSessionID,
		LastSeen:              s.now(),
	}
	if id.Project != nil {
		sess.Project = *id.Project
	}
	if id.Repo != nil {
		sess.Repo = *id.Repo
	}
	err := s.putRegistration(b, sess, received)
	if err == nil {
		_, err = s.store.EvictSessions(s.now())
	}
	s.labels.evict(s.now())
	s.children.evict(s.now())
	if err != nil {
		http.Error(w, "session table unwritable", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// putRegistration stores sess and starts the child b asks for, as one step to
// every export and every other registration.
func (s *Server) putRegistration(b registrationBody, sess usagestate.Session, received time.Time) error {
	s.registering.Lock()
	defer s.registering.Unlock()
	if err := s.store.PutSession(b.SessionID, sess); err != nil {
		return err
	}
	s.startChild(b.SessionID, b.ParentSessionID, b.AwaitParent, received)
	return nil
}
