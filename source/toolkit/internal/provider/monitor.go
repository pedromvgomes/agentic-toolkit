package provider

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"uuid"

	"golang.org/x/mod/semver"

	"github.com/pedromvgomes/agentic-toolkit/internal/sessioninit"
	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
	"github.com/pedromvgomes/agentic-toolkit/internal/usageidentity"
)

// registrationTimeout bounds what one registration delays a run by, the version
// check and the probe included. A variable so a test can shorten it.
var registrationTimeout = 5 * time.Second

// directExportVersion is the oldest Claude Code whose managed settings cannot
// make the logs export unsafe. They are out of agtk's sight and override what it
// sets. Before v2.1.217, headers set there, an organisation's token among them,
// go to the collector's port. Before v2.1.191, a proxy set there or in the shell
// gets the export in clear text, account email included. An older one is
// therefore never registered, whatever the environment says.
const directExportVersion = "v2.1.217"

// Monitor gives each model run its own session under the one that started agtk.
// The zero value gives none, so a run is left as it is.
type Monitor struct {
	collectorPort int
	parent        string
	cwd           string
	project       string
	environment   string
	awaitParent   bool
	// ownHeaders says the shell's own exporters send credentials or other
	// headers that a registered run would also send to the collector's port.
	ownHeaders bool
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
		ownHeaders:  telemetryOn(getenv) && getenv("OTEL_EXPORTER_OTLP_HEADERS") != "",
		startedAt:   startedAt.UTC(),
	}
}

// telemetryOn reports whether the shell has Claude Code's telemetry switched on.
func telemetryOn(getenv func(string) string) bool {
	switch strings.ToLower(strings.TrimSpace(getenv("CLAUDE_CODE_ENABLE_TELEMETRY"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// exportsDirectly reports whether the claude a run in dir starts is known to be
// at least directExportVersion. A version manager picks one by directory. It
// prints its version as "2.1.358 (Claude Code)".
func exportsDirectly(ctx context.Context, dir string) bool {
	cmd := exec.CommandContext(ctx, "claude", "--version")
	cmd.Dir = dir
	// A grandchild that keeps stdout open would otherwise outlast the timeout.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	version, _, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	// An invalid version compares as older than any valid one.
	return semver.Compare("v"+version, directExportVersion) >= 0
}

// Session makes the session of one run of the provider name, started in dir, and
// registers it with the collector, so it is called once for every launch. Only a
// claudecode run has one. A registration that fails leaves the session
// unregistered and is reported nowhere: the run goes ahead either way. So does
// one whose Claude Code could export through a proxy or whose shell exports
// headers of its own, which is never registered: registering is what turns the
// export to the collector on.
func (m Monitor) Session(ctx context.Context, name, dir string) Session {
	if m.parent == "" || name != "claudecode" {
		return Session{}
	}
	ctx, cancel := context.WithTimeout(ctx, registrationTimeout)
	defer cancel()
	id := uuid.New().String()
	if m.ownHeaders || !exportsDirectly(ctx, dir) {
		return Session{ID: id, CollectorPort: m.collectorPort}
	}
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
