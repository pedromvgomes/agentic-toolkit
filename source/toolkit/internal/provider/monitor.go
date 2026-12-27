package provider

import (
	"context"
	"path/filepath"
	"strings"
	"time"
	"uuid"

	"github.com/pedromvgomes/agentic-toolkit/internal/sessioninit"
	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
	"github.com/pedromvgomes/agentic-toolkit/internal/usageidentity"
)

// registrationTimeout bounds what one registration delays a run by, the probe
// included. A variable so a test can shorten it.
var registrationTimeout = 5 * time.Second

// Monitor gives each model run its own session under the one that started agtk.
// The zero value gives none, so a run is left as it is.
type Monitor struct {
	collectorPort int
	parent        string
	cwd           string
	project       string
	environment   string
	awaitParent   bool
	// startedAt places every run in the prompt and skill the parent was in when
	// the command started. A later run of a panel launches minutes after that,
	// when the parent may have moved on.
	startedAt time.Time
}

// NewMonitor is the Monitor of a command running in dir, "" being this
// process's own directory, that started at startedAt. It is the zero value
// unless AGTK_SESSION_ID is set and not blank.
func NewMonitor(getenv func(string) string, dir string, collectorPort int, startedAt time.Time) Monitor {
	parent := strings.TrimSpace(getenv(sessioninit.EnvSessionID))
	if parent == "" {
		return Monitor{}
	}
	// A directory that cannot be resolved costs the rows their repo and nothing
	// else.
	cwd, _ := filepath.Abs(dir)
	return Monitor{
		collectorPort: collectorPort,
		parent:        parent,
		cwd:           cwd,
		project:       getenv(usageidentity.ProjectEnv),
		environment:   sessioninit.Environment(getenv),
		// Only a parent that is itself a Claude Code session emits the events
		// its children's rows wait for. Waiting on any other parent holds rows
		// back that a finished CI job then loses.
		awaitParent: getenv("CLAUDE_CODE_SESSION_ID") == parent,
		startedAt:   startedAt.UTC(),
	}
}

// Session makes the session of one run of the provider name and registers it
// with the collector, so it is called once for every launch. Only a claudecode
// run has one. A registration that fails leaves the session unregistered and is
// reported nowhere: the run goes ahead either way.
func (m Monitor) Session(ctx context.Context, name string) Session {
	if m.parent == "" || name != "claudecode" {
		return Session{}
	}
	ctx, cancel := context.WithTimeout(ctx, registrationTimeout)
	defer cancel()
	id := uuid.New().String()
	err := sessionreg.Register(ctx, m.collectorPort, sessionreg.RegistrationBody{
		SessionID:             id,
		ParentSessionID:       m.parent,
		Cwd:                   m.cwd,
		MonitoringEnvironment: m.environment,
		Project:               m.project,
		AwaitParent:           m.awaitParent,
		StartedAt:             m.startedAt,
	})
	return Session{ID: id, Registered: err == nil, CollectorPort: m.collectorPort}
}
