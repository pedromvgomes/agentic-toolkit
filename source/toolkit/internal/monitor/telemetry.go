package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const (
	settingsFileName = "settings.json"
	configDirEnv     = "CLAUDE_CONFIG_DIR"

	telemetryEnableEnv = "CLAUDE_CODE_ENABLE_TELEMETRY"
	logsExporterEnv    = "OTEL_LOGS_EXPORTER"
	logsProtocolEnv    = "OTEL_EXPORTER_OTLP_LOGS_PROTOCOL"
	logsEndpointEnv    = "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"
	logsIntervalEnv    = "OTEL_LOGS_EXPORT_INTERVAL"
	logToolDetailsEnv  = "OTEL_LOG_TOOL_DETAILS"
	tracesExporterEnv  = "OTEL_TRACES_EXPORTER"
	betaTracingEnv     = "ENABLE_BETA_TRACING_DETAILED"
	betaEndpointEnv    = "BETA_TRACING_ENDPOINT"
	headersEnv         = "OTEL_EXPORTER_OTLP_HEADERS"
	logsHeadersEnv     = "OTEL_EXPORTER_OTLP_LOGS_HEADERS"
)

const (
	// proxylessLogsVersion is the oldest Claude Code that sends a loopback logs
	// export directly when a proxy variable is set.
	proxylessLogsVersion = "2.1.113"
	claudeVersionTimeout = 5 * time.Second
)

// ownEndpoint matches a logs endpoint that is the Collector's, on any port.
var ownEndpoint = regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+/v1/logs$`)

// TelemetryConfig is what InitTelemetry needs.
type TelemetryConfig struct {
	// Dir is the directory of Claude Code's user settings file, as SettingsDir
	// returns it.
	Dir string
	// Port is the collector's loopback port, usage.collector_port.
	Port int
	// LookupEnv reads one variable of the command's environment. Nil is
	// os.LookupEnv.
	LookupEnv func(name string) (string, bool)
	// ClaudeVersion is the output of `claude --version`, read only when a proxy
	// variable is set. Nil runs the claude on PATH.
	ClaudeVersion func() (string, error)
}

// SettingsDir is the directory CLAUDE_CONFIG_DIR names, else ~/.claude.
func SettingsDir() (string, error) {
	if dir := os.Getenv(configDirEnv); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude"), nil
}

// InitTelemetry sets the variables under env in Claude Code's user settings
// file that make a session export its log events to the Collector. Every other
// setting keeps its value, and nothing is written when the variables already
// hold theirs. It refuses, writing nothing, when OTEL_LOGS_EXPORTER,
// OTEL_EXPORTER_OTLP_LOGS_ENDPOINT or OTEL_EXPORTER_OTLP_LOGS_PROTOCOL is set
// non-empty in the file or the environment and the logs endpoint of that same
// source is not http://127.0.0.1:<any port>/v1/logs. A loopback endpoint on
// another port is replaced, with the exporter and protocol beside it, though it
// may be a collector of the person's own.
//
// It also refuses when OTEL_EXPORTER_OTLP_HEADERS or
// OTEL_EXPORTER_OTLP_LOGS_HEADERS is set non-empty in the file or the
// environment, whatever the logs endpoint is: headers carry credentials, and
// would be sent to the Collector's port with the logs. The same holds when the
// otelHeadersHelper setting, a script whose output Claude Code adds as headers,
// is set in the file. It is read from the user settings file only.
//
// It also refuses when OTEL_LOG_TOOL_DETAILS, the file's value or else the
// environment's, is set and is not on: turning it on would send command text to
// every destination of a person who switched it off. When neither sets it, it
// refuses if OTEL_TRACES_EXPORTER, the file's value or else the environment's,
// is set and is not none: turning it on would add command text to traces the
// person already exports. It also refuses then if detailed beta tracing is on
// (ENABLE_BETA_TRACING_DETAILED) and BETA_TRACING_ENDPOINT is set, each the
// file's value or else the environment's: turning it on would send command text
// to that endpoint. With OTEL_LOG_TOOL_DETAILS on, beta tracing is accepted
// though it moves the logs, which the Outcome states.
//
// It also refuses when https_proxy, HTTPS_PROXY, http_proxy or HTTP_PROXY is set
// non-empty in the file or the environment and the installed Claude Code is
// older than 2.1.113, which sends the logs through that proxy. The version is
// read only then, from the claude on PATH; when it cannot be read or parsed the
// command proceeds, and the Outcome's warning is all that covers it. A session
// of another version run later is not covered.
//
// The Outcome is one line, which also names each variable whose value in the
// file is replaced or whose value in the environment is overridden, with that
// value, and says when agtk's render owns env in this file and so removes the
// variables.
//
// What else the variables reach depends on Claude Code's version, its other
// variables and the account. The line states that in full on every run, as
// conditions that hold for any configuration: a line guessing at what a session
// will export is false for some setup. Metrics exporters are not detected.
//
// Managed settings are not read. They outrank these variables, and a logs
// destination they set receives the tool details too.
func InitTelemetry(cfg TelemetryConfig) (Outcome, error) {
	lookup := cfg.LookupEnv
	if lookup == nil {
		lookup = os.LookupEnv
	}
	version := cfg.ClaudeVersion
	if version == nil {
		version = installedClaudeVersion
	}
	path := filepath.Join(cfg.Dir, settingsFileName)
	target, err := resolveSettings(path)
	if err != nil {
		return Outcome{}, err
	}
	file, err := readSettings(target)
	if err != nil {
		return Outcome{}, fmt.Errorf("%s: %w", path, err)
	}

	settings, env := file.settings, file.env
	// An empty value is an unset one, as OpenTelemetry reads it.
	envVar := func(name string) (string, bool) {
		v, ok := lookup(name)
		return v, ok && v != ""
	}
	if err := refusal(path, env, settings["otelHeadersHelper"], envVar, version); err != nil {
		return Outcome{}, err
	}

	endpoint := "http://127.0.0.1:" + strconv.Itoa(cfg.Port) + "/v1/logs"
	wanted := []struct{ name, value string }{
		{telemetryEnableEnv, "1"},
		{logsExporterEnv, "otlp"},
		{logsProtocolEnv, "http/json"},
		{logsEndpointEnv, endpoint},
		{logsIntervalEnv, "1000"},
		{logToolDetailsEnv, "1"},
	}
	changed := false
	var replaced, overridden []string
	// quoted is a value as JSON, which keeps the message on one line. Every value
	// is decoded JSON or a string, so encoding it cannot fail.
	quoted := func(v any) string {
		data, _ := encodeJSON(v, "")
		return strings.TrimSpace(string(data))
	}
	for _, w := range wanted {
		old, had := env[w.name]
		if old == any(w.value) {
			continue
		}
		if had {
			replaced = append(replaced, w.name+" (was "+quoted(old)+")")
		}
		if v, set := envVar(w.name); !had && set && v != w.value {
			overridden = append(overridden, w.name+" (was "+quoted(v)+" in the environment)")
		}
		env[w.name] = w.value
		changed = true
	}

	state := "already set in"
	if changed {
		settings["env"] = env
		data, err := encodeJSON(settings, "  ")
		if err != nil {
			return Outcome{}, err
		}
		if err := replaceFile(target, file.read, data, file.mode); err != nil {
			return Outcome{}, fmt.Errorf("write %s: %w", path, err)
		}
		state = "written to"
	}
	msg := fmt.Sprintf("telemetry %s %s: logs go to %s, or to BETA_TRACING_ENDPOINT instead while Claude Code's detailed beta tracing is active"+
		"; telemetry is also on for traces and metrics you export yourself"+
		"; logs and traces carry tool inputs such as command text wherever they go"+
		"; Claude Code older than "+proxylessLogsVersion+" sends the logs through HTTPS_PROXY or HTTP_PROXY when one is set, whatever NO_PROXY says, so use "+proxylessLogsVersion+" or newer"+
		"; managed settings can override all of this; running sessions keep their old settings", state, path, endpoint)
	if len(replaced) > 0 {
		msg += "; replaced " + strings.Join(replaced, ", ")
	}
	if len(overridden) > 0 {
		msg += "; overrode " + strings.Join(overridden, ", ")
	}
	if rendersEnv(settings) {
		msg += "; agtk's render owns env in this file and the next `agtk render --scope user` removes these variables, so run `agtk monitor init` again after it"
	}
	return Outcome{Message: msg}, nil
}

// refusal is why InitTelemetry must write nothing, or nil. path is the settings
// file, env its env object, helper its otelHeadersHelper value, envVar reads a
// non-empty variable of the environment and version the installed Claude Code.
func refusal(path string, env map[string]any, helper any, envVar func(name string) (string, bool), version func() (string, error)) error {
	fileVar := func(name string) (string, bool) {
		v, ok := env[name]
		s, isString := v.(string)
		return s, ok && (!isString || s != "")
	}
	if name := foreignLogs(fileVar); name != "" {
		return fmt.Errorf("%s is set in %s, whose logs endpoint is not the collector's; nothing was written", name, path)
	}
	// The settings file wins over the environment, so writing would redirect
	// what the environment configures.
	if name := foreignLogs(envVar); name != "" {
		return fmt.Errorf("%s is set in the environment, whose logs endpoint is not the collector's; nothing was written", name)
	}

	// effective is the value of a variable, the file's or else the
	// environment's, and where it is set, "" when neither sets it.
	effective := func(name string) (value any, where string) {
		if _, ok := fileVar(name); ok {
			return env[name], path
		}
		if v, ok := envVar(name); ok {
			return v, "the environment"
		}
		return nil, ""
	}

	for _, name := range []string{headersEnv, logsHeadersEnv} {
		if _, where := effective(name); where != "" {
			// The value is a credential and stays out of the message.
			return fmt.Errorf("%s is set in %s, and its headers would be sent to the collector's port with the logs; nothing was written; remove it to proceed", name, where)
		}
	}

	if helper != nil && helper != "" {
		return fmt.Errorf("otelHeadersHelper is set in %s, and its headers would be sent to the collector's port with the logs; nothing was written; remove it to proceed", path)
	}

	details, where := effective(logToolDetailsEnv)
	if where != "" && !isOn(details) {
		return fmt.Errorf("%s is set in %s and is not on; nothing was written; remove it or set it to 1", logToolDetailsEnv, where)
	}
	if where == "" {
		if err := tracesRefusal(effective); err != nil {
			return err
		}
	}
	// Last, so that no process starts for a run refused on other grounds.
	return proxyRefusal(effective, version)
}

// proxyRefusal is why a proxy variable stops InitTelemetry, or nil: a Claude
// Code older than proxylessLogsVersion sends the logs through the proxy. A
// version that cannot be read or parsed is not refused. effective reads a
// variable and names where it is set, "" when nowhere.
func proxyRefusal(effective func(name string) (any, string), version func() (string, error)) error {
	for _, name := range []string{"https_proxy", "HTTPS_PROXY", "http_proxy", "HTTP_PROXY"} {
		_, where := effective(name)
		if where == "" {
			continue
		}
		out, err := version()
		fields := strings.Fields(out)
		if err != nil || len(fields) == 0 {
			return nil
		}
		// Canonical differs from its argument for anything but a full version.
		v := "v" + fields[0]
		if semver.Canonical(v) != v || semver.Compare(v, "v"+proxylessLogsVersion) >= 0 {
			return nil
		}
		// The value can hold a password and stays out of the message.
		return fmt.Errorf("%s is set in %s, and the installed Claude Code %s is older than %s and would send the logs, command text included, through that proxy; nothing was written; update Claude Code to proceed", name, where, fields[0], proxylessLogsVersion)
	}
	return nil
}

// installedClaudeVersion is the standard output of `claude --version`.
func installedClaudeVersion() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), claudeVersionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "--version")
	// A child of claude holding stdout open would otherwise outlast the timeout.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	return string(out), err
}

// tracesRefusal is why OTEL_LOG_TOOL_DETAILS, which neither source sets, must
// not be turned on, or nil: it adds tool inputs to the spans of a traces
// exporter, and to what detailed beta tracing sends to BETA_TRACING_ENDPOINT,
// whatever OTEL_TRACES_EXPORTER says. effective reads a variable and names
// where it is set, "" when nowhere.
func tracesRefusal(effective func(name string) (any, string)) error {
	exporter, where := effective(tracesExporterEnv)
	if where != "" && !strings.EqualFold(strings.TrimSpace(fmt.Sprint(exporter)), "none") {
		return fmt.Errorf("%s is set in %s, and tool inputs, such as command text, would be added to those traces; nothing was written; set %s to 1 to proceed", tracesExporterEnv, where, logToolDetailsEnv)
	}
	beta, _ := effective(betaTracingEnv)
	if _, where := effective(betaEndpointEnv); where != "" && isOn(beta) {
		return fmt.Errorf("%s is set in %s with detailed beta tracing on, and tool inputs, such as command text, would be sent there; nothing was written; set %s to 1 to proceed", betaEndpointEnv, where, logToolDetailsEnv)
	}
	return nil
}

// isOn reports whether a variable's value switches it on: 1, true, yes or on in
// any case, or the JSON number 1 or true. Surrounding whitespace is ignored, as
// Claude Code ignores it.
func isOn(v any) bool {
	return slices.Contains([]string{"1", "true", "yes", "on"}, strings.ToLower(strings.TrimSpace(fmt.Sprint(v))))
}

// rendersEnv reports whether _meta.agtk.managed lists env: a render deletes
// each key listed there as a whole. A missing or oddly shaped marker lists
// nothing.
func rendersEnv(settings map[string]any) bool {
	meta, _ := settings["_meta"].(map[string]any)
	agtk, _ := meta["agtk"].(map[string]any)
	managed, _ := agtk["managed"].([]any)
	return slices.Contains(managed, any("env"))
}

// foreignLogs names a logs variable one source sets without its logs endpoint
// being the Collector's, or is "" when the source sets none of the logs
// variables or its logs endpoint is the Collector's. get reports whether a
// variable is set; a value that is not a string is never the Collector's
// endpoint.
func foreignLogs(get func(name string) (string, bool)) string {
	if endpoint, ok := get(logsEndpointEnv); ok {
		if ownEndpoint.MatchString(endpoint) {
			return ""
		}
		return logsEndpointEnv
	}
	for _, name := range []string{logsExporterEnv, logsProtocolEnv} {
		if _, ok := get(name); ok {
			return name
		}
	}
	return ""
}

// resolveSettings follows the symlinks of path, so that a write replaces the
// file a link leads to and leaves the link. A missing file resolves to path.
func resolveSettings(path string) (string, error) {
	target, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return target, err
	}
	if _, lerr := os.Lstat(path); lerr == nil {
		return target, fmt.Errorf("%s: the symlink points at nothing", path)
	}
	return path, nil
}

// settingsFile is what a rewrite of the settings file needs from reading it.
type settingsFile struct {
	// settings is the top-level object and env its env object.
	settings, env map[string]any
	// read is the file's bytes, nil only for a missing file.
	read []byte
	// mode is the mode a rewrite keeps.
	mode os.FileMode
}

// readSettings reads the settings file at path. A missing or blank file holds no
// settings.
func readSettings(path string) (settingsFile, error) {
	file := settingsFile{settings: map[string]any{}, env: map[string]any{}, mode: fileMode}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return file, nil
	}
	if err != nil {
		return settingsFile{}, err
	}
	file.read, err = os.ReadFile(path) // #nosec G304 -- the user's own settings file
	if err != nil {
		return settingsFile{}, err
	}
	file.mode = info.Mode().Perm()
	if len(bytes.TrimSpace(file.read)) == 0 {
		return file, nil
	}
	// json.Number keeps a large integer from being rounded on the way back.
	dec := json.NewDecoder(bytes.NewReader(file.read))
	dec.UseNumber()
	var top any
	decodeErr := dec.Decode(&top)
	// Decode stops after the first value, so only EOF may follow it.
	if _, endErr := dec.Token(); decodeErr != nil || !errors.Is(endErr, io.EOF) {
		return settingsFile{}, errors.New("not valid JSON")
	}
	var ok bool
	if file.settings, ok = top.(map[string]any); !ok {
		return settingsFile{}, errors.New("the top level is not an object")
	}
	if v, present := file.settings["env"]; present {
		if file.env, ok = v.(map[string]any); !ok {
			return settingsFile{}, errors.New("env is not an object")
		}
	}
	return file, nil
}

// encodeJSON is v as JSON with <, > and & as they are.
func encodeJSON(v any, indent string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// replaceFile renames a temporary file with data and mode over path, creating
// the directory owner-only when absent.
//
// It fails, leaving path as it is, when path no longer matches read: its bytes,
// or nil for a missing file. A change another program makes between that check
// and the rename is lost.
func replaceFile(path string, read, data []byte, mode os.FileMode) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	_, werr := f.Write(data)
	if err := errors.Join(werr, f.Chmod(mode), f.Sync(), f.Close()); err != nil {
		return err
	}
	now, err := os.ReadFile(path) // #nosec G304 -- the user's own settings file
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if (now == nil) != (read == nil) || !bytes.Equal(now, read) {
		return errors.New("the file changed while it was being updated; nothing was written, run the command again")
	}
	return os.Rename(f.Name(), path)
}
