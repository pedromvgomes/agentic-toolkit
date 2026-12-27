package monitor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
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
	metricsExporterEnv = "OTEL_METRICS_EXPORTER"
	betaEndpointEnv    = "BETA_TRACING_ENDPOINT"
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
// hold theirs. It refuses, writing nothing, when the file or the environment
// sends logs somewhere else. The Outcome is one line, which also names each
// variable not specific to agtk whose value in the file is replaced or whose
// value in the environment is overridden, with that value; names each traces or
// metrics exporter that is on, never its value, with what OTEL_LOG_TOOL_DETAILS
// adds to what it exports (tool inputs for traces, real agent and skill names
// for metrics); and says when agtk's render owns env in this file and so removes
// the variables.
//
// Managed settings are not read. They outrank these variables, and a logs
// destination they set receives the tool details too.
func InitTelemetry(cfg TelemetryConfig) (Outcome, error) {
	lookup := cfg.LookupEnv
	if lookup == nil {
		lookup = os.LookupEnv
	}
	path := filepath.Join(cfg.Dir, settingsFileName)
	target, err := resolveSettings(path)
	if err != nil {
		return Outcome{}, err
	}
	settings, env, read, mode, err := readSettings(target)
	if err != nil {
		return Outcome{}, fmt.Errorf("%s: %w", path, err)
	}

	// An empty value is an unset one, as OpenTelemetry reads it.
	fileVar := func(name string) (string, bool) {
		v, ok := env[name]
		s, isString := v.(string)
		return s, ok && (!isString || s != "")
	}
	envVar := func(name string) (string, bool) {
		v, ok := lookup(name)
		return v, ok && v != ""
	}
	if name := foreignLogs(fileVar); name != "" {
		return Outcome{}, fmt.Errorf("%s is set in %s and sends logs somewhere else; nothing was written", name, path)
	}
	// The settings file wins over the environment, so writing would redirect
	// what the environment configures.
	if name := foreignLogs(envVar); name != "" {
		return Outcome{}, fmt.Errorf("%s is set in the environment and sends logs somewhere else; nothing was written", name)
	}

	endpoint := "http://127.0.0.1:" + strconv.Itoa(cfg.Port) + "/v1/logs"
	wanted := []struct {
		name, value string
		// shared marks a variable a person may set for their own reasons.
		shared bool
	}{
		{telemetryEnableEnv, "1", true},
		{logsExporterEnv, "otlp", false},
		{logsProtocolEnv, "http/json", false},
		{logsEndpointEnv, endpoint, false},
		{logsIntervalEnv, "1000", true},
		{logToolDetailsEnv, "1", true},
	}
	changed := false
	var replaced, overridden []string
	// quoted is a value as JSON, which keeps the message on one line.
	quoted := func(v any) (string, error) {
		data, err := encodeJSON(v, "")
		return strings.TrimSpace(string(data)), err
	}
	for _, w := range wanted {
		old, had := env[w.name]
		if old == any(w.value) {
			continue
		}
		if had && w.shared {
			was, err := quoted(old)
			if err != nil {
				return Outcome{}, err
			}
			replaced = append(replaced, w.name+" (was "+was+")")
		}
		if v, set := envVar(w.name); !had && w.shared && set && v != w.value {
			was, err := quoted(v)
			if err != nil {
				return Outcome{}, err
			}
			overridden = append(overridden, w.name+" (was "+was+" in the environment)")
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
		if err := replaceFile(target, read, data, mode); err != nil {
			return Outcome{}, fmt.Errorf("write %s: %w", path, err)
		}
		state = "written to"
	}
	msg := fmt.Sprintf("telemetry %s %s: logs go to %s unless managed settings say otherwise; running sessions keep their old settings", state, path, endpoint)
	if len(replaced) > 0 {
		msg += "; replaced " + strings.Join(replaced, ", ")
	}
	if len(overridden) > 0 {
		msg += "; overrode " + strings.Join(overridden, ", ")
	}
	for _, exporter := range []struct{ name, details string }{
		{tracesExporterEnv, "adds tool inputs such as command text to it"},
		{metricsExporterEnv, "gives it real agent and skill names in place of placeholders"},
	} {
		v, ok := fileVar(exporter.name)
		// A variable in the file, even an empty one, hides the environment's.
		if _, inFile := env[exporter.name]; !inFile {
			v, ok = envVar(exporter.name)
		}
		if ok && v != "none" {
			msg += "; telemetry is on for what " + exporter.name + " exports too, and " + logToolDetailsEnv + "=1 " + exporter.details
		}
	}
	if rendersEnv(settings) {
		msg += "; agtk's render owns env in this file and the next `agtk render --scope user` removes these variables, so run `agtk monitor init` again after it"
	}
	return Outcome{Message: msg}, nil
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

// foreignLogs names the variable by which one source sends logs somewhere
// other than the Collector, or is "" when the source sets no beta tracing
// endpoint and either sets none of the logs variables or its logs endpoint is
// the Collector's. Claude Code's detailed beta tracing exports logs to the beta
// tracing endpoint instead of through the logs exporter, so that endpoint
// counts whatever the logs variables hold. get reports whether a variable is
// set; a value that is not a string is never the Collector's endpoint.
func foreignLogs(get func(name string) (string, bool)) string {
	if _, ok := get(betaEndpointEnv); ok {
		return betaEndpointEnv
	}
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
		return "", fmt.Errorf("%s: the symlink points at nothing", path)
	}
	return path, nil
}

// readSettings reads the settings object, its env object, the file's bytes and
// the mode a rewrite keeps. A missing or blank file holds no settings; read is
// nil only for a missing one.
func readSettings(path string) (settings, env map[string]any, read []byte, mode os.FileMode, err error) {
	settings, env, mode = map[string]any{}, map[string]any{}, fileMode
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return settings, env, nil, mode, nil
	}
	if err != nil {
		return nil, nil, nil, 0, err
	}
	data, err := os.ReadFile(path) // #nosec G304 -- the user's own settings file
	if err != nil {
		return nil, nil, nil, 0, err
	}
	mode = info.Mode().Perm()
	if len(bytes.TrimSpace(data)) == 0 {
		return settings, env, data, mode, nil
	}
	// Valid rejects anything after the first value, which a Decoder leaves
	// unread.
	if !json.Valid(data) {
		return nil, nil, nil, 0, errors.New("not valid JSON")
	}
	// json.Number keeps a large integer from being rounded on the way back.
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var top any
	if err := dec.Decode(&top); err != nil {
		return nil, nil, nil, 0, err
	}
	settings, ok := top.(map[string]any)
	if !ok {
		return nil, nil, nil, 0, errors.New("the top level is not an object")
	}
	if v, present := settings["env"]; present {
		if env, ok = v.(map[string]any); !ok {
			return nil, nil, nil, 0, errors.New("env is not an object")
		}
	}
	return settings, env, data, mode, nil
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
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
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
