package tests

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// monitorHome is a HOME with a parseable ingest token naming a stub endpoint
// and a collector port nothing listens on. The cleanup stops the collector
// the test started and kills whatever the pid file still names, so a failing
// test leaks no daemon.
type monitorHome struct {
	opts   binaryOptions
	secret string
	state  string
}

func newMonitorHome(t *testing.T) *monitorHome {
	t.Helper()
	ingest := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(ingest.Close)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()

	token := ingestToken(t, ingest.URL).String()
	h := &monitorHome{
		opts: binaryOptions{
			Home:   t.TempDir(),
			Token:  token,
			Config: fmt.Sprintf("usage:\n  collector_port: %d\n", port),
		},
		secret: secretOf(token),
	}
	t.Cleanup(func() {
		run := runBinaryWith(t, h.opts, "monitor", "stop")
		h.state = run.StateDir
		raw, err := os.ReadFile(filepath.Join(run.StateDir, "collector.pid"))
		if err != nil {
			return
		}
		// The pid file holds "<pid> <port>".
		fields := strings.Fields(string(raw))
		if len(fields) == 0 {
			return
		}
		if pid, err := strconv.Atoi(fields[0]); err == nil && pid > 1 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	return h
}

func (h *monitorHome) run(t *testing.T, args ...string) binaryRun {
	t.Helper()
	run := runBinaryWith(t, h.opts, append([]string{"monitor"}, args...)...)
	h.state = run.StateDir
	return run
}

func TestMonitorStartRunsTheCollectorAndStopEndsIt(t *testing.T) {
	h := newMonitorHome(t)

	start := h.run(t, "start")
	if start.Code != 0 {
		t.Fatalf("start exited %d: %s", start.Code, start.Stderr)
	}
	if _, err := os.Stat(filepath.Join(h.state, "collector.pid")); err != nil {
		t.Errorf("start left no pid file: %v", err)
	}

	again := h.run(t, "start")
	if again.Code != 0 || !strings.Contains(again.Stdout, "already running") {
		t.Errorf("a second start = exit %d, stdout %q, stderr %q; want exit 0 and \"already running\"", again.Code, again.Stdout, again.Stderr)
	}

	stop := h.run(t, "stop")
	if stop.Code != 0 || !strings.Contains(stop.Stdout, "stopped") {
		t.Errorf("stop = exit %d, stdout %q, stderr %q; want exit 0 and \"stopped\"", stop.Code, stop.Stdout, stop.Stderr)
	}
	if _, err := os.Stat(filepath.Join(h.state, "collector.pid")); !os.IsNotExist(err) {
		t.Errorf("the pid file outlived stop: %v", err)
	}

	gone := h.run(t, "stop")
	if gone.Code != 0 || !strings.Contains(gone.Stdout, "not running") {
		t.Errorf("stop with nothing running = exit %d, stdout %q; want exit 0 and \"not running\"", gone.Code, gone.Stdout)
	}
}

func TestMonitorKeepsTheTokenOutOfItsOutputAndLog(t *testing.T) {
	h := newMonitorHome(t)
	var all strings.Builder
	for i, args := range [][]string{{"start"}, {"start"}, {"stop"}} {
		run := h.run(t, args...)
		if run.Code != 0 {
			t.Fatalf("monitor %s exited %d: %s", args[0], run.Code, run.Stderr)
		}
		if i == 1 && !strings.Contains(run.Stdout, "already running") {
			t.Fatalf("a second start printed %q, want \"already running\"", run.Stdout)
		}
		all.WriteString(run.Stdout + run.Stderr)
	}
	log, err := os.ReadFile(filepath.Join(h.state, "collector.log"))
	if err != nil {
		t.Fatalf("read collector.log: %v", err)
	}
	all.Write(log)
	if strings.Contains(all.String(), h.secret) {
		t.Errorf("the ingest token reached the monitor's output or collector.log: %q", all.String())
	}
}

func TestMonitorStartWithoutATokenExitsOneNamingTheLogin(t *testing.T) {
	h := newMonitorHome(t)
	h.opts.Token = ""
	run := h.run(t, "start")
	if run.Code != 1 || !strings.Contains(run.Stderr, "agtk usage login") {
		t.Errorf("start without a token = exit %d, stderr %q; want exit 1 naming `agtk usage login`", run.Code, run.Stderr)
	}
}

func TestMonitorRunIsHiddenFromHelp(t *testing.T) {
	run := runBinary(t, "monitor", "--help")
	if run.Code != 0 || !strings.Contains(run.Stdout, "start") || strings.Contains(run.Stdout, "\n  run ") {
		t.Errorf("monitor --help = exit %d, stdout %q; want start and stop listed and run hidden", run.Code, run.Stdout)
	}
}

func TestMonitorStopExitsOneWhenAnotherProgramHoldsThePort(t *testing.T) {
	other := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(other.Close)
	port := other.Listener.Addr().(*net.TCPAddr).Port
	run := runBinaryWith(t, binaryOptions{Config: fmt.Sprintf("usage:\n  collector_port: %d\n", port)}, "monitor", "stop")
	if run.Code != 1 || !strings.Contains(run.Stderr, strconv.Itoa(port)) || run.Stdout != "" {
		t.Errorf("stop = exit %d, stdout %q, stderr %q; want exit 1 naming port %d", run.Code, run.Stdout, run.Stderr, port)
	}
}

func TestMonitorCommandsExitOneWithoutAUsableStateDirectory(t *testing.T) {
	home := t.TempDir()
	// A file where the state directory's parent belongs.
	if err := os.WriteFile(filepath.Join(home, ".state"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"start", "stop", "run"} {
		run := runBinaryWith(t, binaryOptions{Home: home}, "monitor", sub)
		if run.Code != 1 || !strings.Contains(run.Stderr, run.StateDir) || run.Stdout != "" {
			t.Errorf("%s = exit %d, stdout %q, stderr %q; want exit 1 naming %s", sub, run.Code, run.Stdout, run.Stderr, run.StateDir)
		}
	}
}

// settingsEnv is the env object of the Claude Code settings file in dir.
func settingsEnv(t *testing.T, dir string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Env map[string]string `json:"env"`
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatalf("settings.json: %v", err)
	}
	return settings.Env
}

const logsEndpointVar = "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"

// claudeOnPath is the PATH entry of a run whose claude reports version, so that
// `monitor init` never runs the machine's own.
func claudeOnPath(t *testing.T, version string) string {
	t.Helper()
	bin := t.TempDir()
	writeFileMode(t, filepath.Join(bin, "claude"), "#!/bin/sh\necho '"+version+" (Claude Code)'\n", 0o700)
	return "PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")
}

func TestMonitorInitWritesTheUserSettingsAndNoUsageState(t *testing.T) {
	run := runBinaryWith(t, binaryOptions{Env: []string{claudeOnPath(t, "2.1.217")}}, "monitor", "init")
	if run.Code != 0 || run.Stderr != "" || !strings.Contains(run.Stdout, "written to") {
		t.Fatalf("init = exit %d, stdout %q, stderr %q; want a written file", run.Code, run.Stdout, run.Stderr)
	}
	env := settingsEnv(t, filepath.Join(run.Home, ".claude"))
	if got := env[logsEndpointVar]; got != "http://127.0.0.1:43180/v1/logs" || len(env) != 6 {
		t.Errorf("env = %v; want six variables with the default port", env)
	}
	if _, err := os.Stat(run.StateDir); !os.IsNotExist(err) {
		t.Errorf("init created the usage state directory: %v", err)
	}
}

func TestMonitorInitWritesUnderClaudeConfigDir(t *testing.T) {
	dir := t.TempDir()
	run := runBinaryWith(t, binaryOptions{Env: []string{"CLAUDE_CONFIG_DIR=" + dir, claudeOnPath(t, "2.1.217")}}, "monitor", "init")
	if run.Code != 0 {
		t.Fatalf("init exited %d: %s", run.Code, run.Stderr)
	}
	if env := settingsEnv(t, dir); env[logsEndpointVar] == "" {
		t.Errorf("env = %v; want the logs endpoint", env)
	}
	if _, err := os.Stat(filepath.Join(run.Home, ".claude")); !os.IsNotExist(err) {
		t.Errorf("init wrote under HOME beside CLAUDE_CONFIG_DIR: %v", err)
	}
}

func TestMonitorInitFollowsTheCollectorPort(t *testing.T) {
	opts := binaryOptions{Home: t.TempDir(), Config: "usage:\n  collector_port: 45001\n"}
	for _, step := range []struct {
		env  []string
		port string
	}{
		{nil, "45001"},
		{[]string{"AGTK_USAGE_COLLECTOR_PORT=45002"}, "45002"},
	} {
		opts.Env = append(step.env, claudeOnPath(t, "2.1.217"))
		run := runBinaryWith(t, opts, "monitor", "init")
		if run.Code != 0 {
			t.Fatalf("init exited %d: %s", run.Code, run.Stderr)
		}
		want := "http://127.0.0.1:" + step.port + "/v1/logs"
		if got := settingsEnv(t, filepath.Join(run.Home, ".claude"))[logsEndpointVar]; got != want {
			t.Errorf("endpoint = %q, want %q", got, want)
		}
	}
}

func TestMonitorInitRefusesLogsThatGoElsewhere(t *testing.T) {
	const elsewhere = "https://collector.example/v1/logs"
	file := `{"env":{"` + logsEndpointVar + `":"` + elsewhere + `"}}`
	for name, tc := range map[string]struct {
		file string
		env  []string
	}{
		"in the settings file": {file: file},
		"in the environment":   {file: `{}`, env: []string{logsEndpointVar + "=" + elsewhere}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "settings.json")
			writeFileMode(t, path, tc.file, 0o600)
			run := runBinaryWith(t, binaryOptions{Env: append([]string{"CLAUDE_CONFIG_DIR=" + dir, claudeOnPath(t, "2.1.217")}, tc.env...)}, "monitor", "init")
			if run.Code != 1 || run.Stdout != "" || !strings.Contains(run.Stderr, logsEndpointVar) || strings.Contains(run.Stderr, elsewhere) {
				t.Errorf("init = exit %d, stdout %q, stderr %q; want exit 1 naming the variable and not its value", run.Code, run.Stdout, run.Stderr)
			}
			if got := fileContent(t, path); got != tc.file {
				t.Errorf("a refused init changed the file to %q", got)
			}
		})
	}
}

func TestMonitorInitRefusesAnOlderClaudeCode(t *testing.T) {
	run := runBinaryWith(t, binaryOptions{Env: []string{claudeOnPath(t, "2.1.216")}}, "monitor", "init")
	if run.Code != 1 || run.Stdout != "" || !strings.Contains(run.Stderr, "2.1.216") {
		t.Errorf("init = exit %d, stdout %q, stderr %q; want exit 1 naming the version", run.Code, run.Stdout, run.Stderr)
	}
	if _, err := os.Stat(filepath.Join(run.Home, ".claude")); !os.IsNotExist(err) {
		t.Errorf("a refused init wrote settings: %v", err)
	}
}

func TestMonitorInitTakesNoArguments(t *testing.T) {
	run := runBinaryWith(t, binaryOptions{}, "monitor", "init", "extra")
	if run.Code != usageErrorExit {
		t.Errorf("init extra = exit %d, stderr %q; want %d", run.Code, run.Stderr, usageErrorExit)
	}
	if _, err := os.Stat(filepath.Join(run.Home, ".claude")); !os.IsNotExist(err) {
		t.Errorf("a usage error wrote settings: %v", err)
	}
}
