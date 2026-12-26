package collector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usageidentity"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// maxRegistration bounds a registration body.
const maxRegistration = 64 << 10

// resolveTimeout bounds resolving a registration's identity. It must stay
// below registerTimeout in internal/monitor, so that a session whose lookup is
// slow is stored and answered while its client still waits; a client that has
// given up leaves the session unregistered and its events dropped.
const resolveTimeout = 3 * time.Second

// environments are the monitoring_environment values the ingest contract
// accepts.
var environments = []string{"LOCAL", "GHA", "CLAUDE_CLOUD", "AGENTIC_FACTORY"}

// RegistrationBody is the JSON a client posts to register a session.
type RegistrationBody struct {
	SessionID             string `json:"session_id"`
	ParentSessionID       string `json:"parent_session_id"`
	Cwd                   string `json:"cwd"`
	MonitoringEnvironment string `json:"monitoring_environment"`
	Project               string `json:"project"`
	// AwaitParent asks for the session's rows to carry the prompt and skill
	// its parent was in when the registration was received. A later registration
	// without it undoes that only when it names another parent.
	AwaitParent bool `json:"await_parent,omitempty"`
}

// handleSessions registers a session, replacing any registration under the
// same id, except that the store keeps a parent the new one does not name.
// The Project and repo are resolved once, here; the working directory is used
// for that and only its digest is kept, to tell whether a later registration
// is for the same directory. A lookup cut short has no repo and must not
// replace a complete entry for that directory: nothing is stored for a client
// that gives up, and when the lookup's time bound ends it, PutSessionCutShort
// keeps what an entry with the same digest holds.
func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	received := s.now()
	raw, ok := readBody(w, r, maxRegistration)
	if !ok {
		return
	}
	var b RegistrationBody
	if err := json.Unmarshal(raw, &b); err != nil || b.SessionID == "" || !slices.Contains(environments, b.MonitoringEnvironment) {
		http.Error(w, "invalid registration", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	if s.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, min(s.timeout, resolveTimeout))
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
	if r.Context().Err() != nil {
		return
	}
	sess := usagestate.Session{
		MonitoringEnvironment: b.MonitoringEnvironment,
		ParentSessionID:       b.ParentSessionID,
		LastSeen:              s.now(),
	}
	if b.Cwd != "" {
		sum := sha256.Sum256([]byte(b.Cwd))
		sess.CwdDigest = hex.EncodeToString(sum[:])
	}
	if id.Project != nil {
		sess.Project = *id.Project
	}
	if id.Repo != nil {
		sess.Repo = *id.Repo
	}
	cutShort := ctx.Err() != nil && id.Repo == nil
	err := s.putRegistration(b, sess, cutShort, received)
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

// putRegistration stores sess and has startChild apply b, as one step to
// every export and every other registration. cutShort says that sess's identity
// lookup was cut short.
func (s *Server) putRegistration(b RegistrationBody, sess usagestate.Session, cutShort bool, received time.Time) error {
	s.registering.Lock()
	defer s.registering.Unlock()
	var err error
	if cutShort {
		err = s.store.PutSessionCutShort(b.SessionID, sess, strings.TrimSpace(b.Project) != "")
	} else {
		err = s.store.PutSession(b.SessionID, sess)
	}
	if err != nil {
		return err
	}
	s.startChild(b.SessionID, b.ParentSessionID, b.AwaitParent, received)
	return nil
}
