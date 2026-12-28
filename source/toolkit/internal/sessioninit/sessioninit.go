// Package sessioninit gives a session its id: it takes the id from the caller
// or from the session's source, puts AGTK_SESSION_ID into the session's own
// environment, and resolves what a registration of that session says (ADR
// 0058, ADR 0070). It does not talk to the Collector.
package sessioninit

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
	"github.com/pedromvgomes/agentic-toolkit/internal/usageidentity"
)

// The sources a session can be initialised from. Each is matched exactly, so
// that a misspelt one fails instead of printing into a model's context.
const (
	SourceClaude = "CLAUDE"
	SourceGHA    = "GHA"
	SourceShell  = "SHELL"
)

// EnvSessionID is the variable that carries a session's id.
const EnvSessionID = "AGTK_SESSION_ID"

// ErrUsage marks an argument the command does not accept.
var ErrUsage = errors.New("usage")

// maxHookInput bounds what is read of the session-start hook's input.
const maxHookInput = 1 << 20

// validID is what an id may be: it is written into a file that is run as shell
// code and into one that is read line by line.
var validID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,200}$`)

const idRule = "a session id is 1 to 200 of the characters A-Z a-z 0-9 . _ : -"

// Options configures Run. Every field has a usable zero value.
type Options struct {
	// Stdin holds the session-start hook's input. It is read only for CLAUDE
	// with no id given. Nil means os.Stdin.
	Stdin io.Reader

	// StdinIsTerminal says nothing will end Stdin, so it is not read.
	StdinIsTerminal bool

	// Stdout receives the export line of SHELL, and nothing for any other
	// source. Nil discards it.
	Stdout io.Writer

	// Getenv looks up the environment. Nil means os.Getenv.
	Getenv func(string) string

	// Dir is the process's working directory. Empty means os.Getwd.
	Dir string
}

// Run resolves the session's id and writes AGTK_SESSION_ID for source. A nil
// id means none was given, and the source supplies it.
//
// The returned body is the registration of the session. It is filled whenever
// an id was resolved, which its SessionID says, also beside an error from
// writing the variable: the session is registered either way. An error that
// wraps ErrUsage is about an argument; any other is a failure.
func Run(source string, id *string, opts Options) (sessionreg.RegistrationBody, error) {
	opts = withDefaults(opts)
	var none sessionreg.RegistrationBody
	switch source {
	case SourceClaude, SourceGHA, SourceShell:
	default:
		return none, fmt.Errorf("%w: unknown source %q: want %s, %s or %s", ErrUsage, source, SourceClaude, SourceGHA, SourceShell)
	}

	var session, hookCwd string
	if id != nil {
		if !validID.MatchString(*id) {
			return none, fmt.Errorf("%w: invalid id: %s", ErrUsage, idRule)
		}
		session = *id
	} else {
		var err error
		session, hookCwd, err = sourceID(source, opts)
		if err != nil {
			return none, err
		}
		if !validID.MatchString(session) {
			return none, fmt.Errorf("session init: invalid id from %s: %s", source, idRule)
		}
	}

	body := sessionreg.RegistrationBody{
		SessionID:             session,
		Cwd:                   opts.Dir,
		MonitoringEnvironment: Environment(opts.Getenv),
		Project:               opts.Getenv(usageidentity.ProjectEnv),
		Source:                source,
	}
	// Only a Claude session has a parent: running GHA or SHELL again in the
	// same place would make a session the child of the one it replaces.
	if source == SourceClaude {
		// The hook input's cwd follows the session's cd, so the project
		// directory comes first.
		if dir := opts.Getenv("CLAUDE_PROJECT_DIR"); dir != "" {
			body.Cwd = dir
		} else if hookCwd != "" {
			body.Cwd = hookCwd
		}
		if parent := opts.Getenv(EnvSessionID); parent != session {
			body.ParentSessionID = parent
		}
	}
	return body, write(source, session, opts)
}

func withDefaults(opts Options) Options {
	if opts.Stdin == nil {
		opts.Stdin = os.Stdin
	}
	if opts.Stdout == nil {
		opts.Stdout = io.Discard
	}
	if opts.Getenv == nil {
		opts.Getenv = os.Getenv
	}
	if opts.Dir == "" {
		// A directory that cannot be resolved leaves the registration without
		// one, which costs the repo and not the session's id.
		opts.Dir, _ = os.Getwd()
	}
	return opts
}

// sourceID is the id a source supplies, and for CLAUDE the working directory
// its hook input names.
func sourceID(source string, opts Options) (id, cwd string, err error) {
	switch source {
	case SourceGHA:
		id, err = required(opts.Getenv, "GITHUB_RUN_ID")
		return id, "", err
	case SourceShell:
		return rand.Text(), "", nil
	}
	if opts.StdinIsTerminal {
		return "", "", errors.New("session init: stdin is a terminal: give an id, or pipe the session-start hook's input")
	}
	data, err := io.ReadAll(io.LimitReader(opts.Stdin, maxHookInput))
	if err != nil {
		return "", "", fmt.Errorf("session init: read the hook input: %w", err)
	}
	var input struct {
		SessionID string `json:"session_id"`
		Cwd       string `json:"cwd"`
	}
	if err := json.Unmarshal(data, &input); err != nil {
		return "", "", fmt.Errorf("session init: parse the hook input: %w", err)
	}
	return input.SessionID, input.Cwd, nil
}

func required(getenv func(string) string, name string) (string, error) {
	v := getenv(name)
	if v == "" {
		return "", fmt.Errorf("session init: %s is not set", name)
	}
	return v, nil
}

// Environment is where a session runs. A value the user set is passed on as it
// is, for the Collector to refuse when it is not one it accepts.
func Environment(getenv func(string) string) string {
	if v := strings.TrimSpace(getenv("AGTK_MONITORING_ENVIRONMENT")); v != "" {
		return v
	}
	if getenv("GITHUB_ACTIONS") == "true" {
		return "GHA"
	}
	if getenv("CLAUDE_CODE_REMOTE") == "true" {
		return "CLAUDE_CLOUD"
	}
	return "LOCAL"
}

// write puts the id into the session's environment the way source has it.
func write(source, id string, opts Options) error {
	line := EnvSessionID + "=" + id + "\n"
	variable := "GITHUB_ENV"
	switch source {
	case SourceShell:
		if _, err := io.WriteString(opts.Stdout, "export "+line); err != nil {
			return fmt.Errorf("session init: print the export line: %w", err)
		}
		return nil
	case SourceClaude:
		line, variable = "export "+line, "CLAUDE_ENV_FILE"
	}
	path, err := required(opts.Getenv, variable)
	if err != nil {
		return err
	}
	if err := appendLine(path, line); err != nil {
		return fmt.Errorf("session init: write %s: %w", variable, err)
	}
	return nil
}

// appendLine adds line to the file in one write and never truncates it: other
// hooks and steps write there too. The write starts with a newline when the
// file does not end in one, so line never joins another writer's.
func appendLine(path, line string) (err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o600) // #nosec G304 -- the path is the one the session's own environment names
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if size := info.Size(); size > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, size-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			line = "\n" + line
		}
	}
	_, err = f.WriteString(line)
	return err
}
