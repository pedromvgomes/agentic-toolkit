package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"go.vipengele.org/cli/core/command/config"
	"go.vipengele.org/cli/spec"
	"go.vipengele.org/cli/spec/paths"

	agtkconfig "github.com/pedromvgomes/agentic-toolkit/internal/config"
	"github.com/pedromvgomes/agentic-toolkit/internal/identity"
	"github.com/pedromvgomes/agentic-toolkit/internal/sessioninit"
	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
)

const (
	sessionSummary     = "Give a session an id and register it for token-usage collection"
	sessionInitSummary = "Set AGTK_SESSION_ID for a session and register it with the collector"
	sessionInitLong    = "Sets AGTK_SESSION_ID in the session's own environment. <source> is one of,\n" +
		"spelt exactly:\n" +
		"  CLAUDE  the id is session_id of the session-start hook's JSON on stdin;\n" +
		"          an export line is appended to the file CLAUDE_ENV_FILE names\n" +
		"  GHA     the id is GITHUB_RUN_ID; a line is appended to the file\n" +
		"          GITHUB_ENV names\n" +
		"  SHELL   the id is new and random; an export line is printed, for\n" +
		"          eval \"$(agtk session init SHELL)\"\n" +
		"An [id] given wins over the source's own, and stdin is not read. An id is 1\n" +
		"to 200 of the characters A-Z a-z 0-9 . _ : -. CLAUDE and GHA print nothing\n" +
		"on stdout.\n" +
		"\n" +
		"The session is then registered with the collector on usage.collector_port,\n" +
		"with its working directory, AGTK_PROJECT when set and its monitoring\n" +
		"environment: AGTK_MONITORING_ENVIRONMENT when set, else GHA in GitHub\n" +
		"Actions, else CLAUDE_CLOUD in a Claude Code cloud session, else LOCAL. A\n" +
		"CLAUDE session started where AGTK_SESSION_ID holds another id records it as\n" +
		"its parent. With no collector running nothing is sent or printed. A failed\n" +
		"registration, or a configuration that does not load, prints one line on\n" +
		"stderr and leaves the exit code as it is.\n" +
		"\n" +
		"Exit codes:\n" +
		"  0  the variable is set\n" +
		"  1  the variable is not set: a variable the source needs is unset, the hook\n" +
		"     input cannot be read, the source's id is not valid or the file cannot\n" +
		"     be written\n" +
		"  2  unknown source, invalid [id] or wrong number of arguments"
)

// newSessionSpec is the session group. It runs nothing itself.
func newSessionSpec() *spec.Command {
	return &spec.Command{
		Name:     "session",
		Summary:  sessionSummary,
		Commands: []*spec.Command{newSessionInitSpec(), newSessionPromptSpec()},
	}
}

// newSessionInitSpec is `session init` as a session-start hook runs it. It
// skips the update check, which would make each of those starts a network
// call, and the configuration, so a broken user configuration cannot leave a
// session without its id.
func newSessionInitSpec() *spec.Command {
	return &spec.Command{
		Name:        "init",
		Summary:     sessionInitSummary,
		Description: synopsis("agtk session init <source> [id]", sessionInitLong),
		Args:        spec.RangeArgs(1, 2),
		Annotations: map[string]string{
			spec.SkipConfig:      "",
			spec.SkipUpdateCheck: "",
		},
		Run: runSessionInit,
	}
}

func runSessionInit(ctx context.Context, inv *spec.Invocation) error {
	var id *string
	if len(inv.Args) > 1 {
		id = &inv.Args[1]
	}
	body, err := sessioninit.Run(inv.Args[0], id, sessioninit.Options{
		Stdin:           inv.Env.Stdin,
		StdinIsTerminal: inv.Env.IsTerminal(spec.Stdin),
		Stdout:          inv.Env.Stdout,
		Getenv: func(key string) string {
			v, _ := inv.Env.LookupEnv(key)
			return v
		},
		Dir: inv.Env.WorkDir,
	})
	if body.SessionID != "" {
		registerSession(ctx, inv, body)
	}
	if errors.Is(err, sessioninit.ErrUsage) {
		return &flagUsageError{msg: err.Error()}
	}
	return err
}

// registerSession registers body with the collector. It reports a failure on
// stderr in one line and returns nothing: the session has its id either way.
func registerSession(ctx context.Context, inv *spec.Invocation, body sessionreg.RegistrationBody) {
	port, err := collectorPort(ctx, inv)
	if err != nil {
		fmt.Fprintf(inv.Env.Stderr, "agtk: session not registered: load config: %s\n", strings.ReplaceAll(err.Error(), "\n", "; "))
		return
	}
	err = sessionreg.Register(ctx, port, body)
	switch {
	case errors.Is(err, sessionreg.ErrNoCollector):
	case errors.Is(err, sessionreg.ErrRejected):
		fmt.Fprintf(inv.Env.Stderr, "agtk: session not registered: %v to AGTK_MONITORING_ENVIRONMENT %q\n", err, body.MonitoringEnvironment)
	case err != nil:
		fmt.Fprintf(inv.Env.Stderr, "agtk: session not registered: %v\n", err)
	}
}

// collectorPort is usage.collector_port from the config.yaml and the AGTK_
// variables the App loads, for a command annotated spec.SkipConfig.
func collectorPort(ctx context.Context, inv *spec.Invocation) (int, error) {
	dirs, err := appDirs(ctx, inv, paths.Config)
	if err != nil {
		return 0, err
	}
	res, err := config.Options[agtkconfig.Config]{
		Path:      filepath.Join(dirs.Config(), "config.yaml"),
		Defaults:  agtkconfig.Default(),
		EnvPrefix: identity.Agtk().EnvPrefix,
	}.Load(inv)
	if err != nil {
		return 0, err
	}
	return res.Value().Usage.CollectorPort, nil
}
