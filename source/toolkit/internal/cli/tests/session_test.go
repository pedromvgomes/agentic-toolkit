package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
)

// noDaemonConfig names a collector port nothing listens on, so a run never
// reaches a collector of the machine's own.
func noDaemonConfig(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return fmt.Sprintf("usage:\n  collector_port: %d\n", port)
}

// sessionInit runs `session init args...` under opts.
func sessionInit(t *testing.T, opts binaryOptions, stdin string, env []string, args ...string) binaryRun {
	t.Helper()
	opts.Stdin, opts.Env = stdin, env
	return runBinaryWith(t, opts, append([]string{"session", "init"}, args...)...)
}

func hookInput(id string) string { return `{"session_id":"` + id + `","cwd":"/nowhere"}` }

// fileContent is the content of path, "" when there is no such file.
func fileContent(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func TestSessionInitSetsTheVariableSilentlyWithoutADaemon(t *testing.T) {
	opts := binaryOptions{Config: noDaemonConfig(t)}
	file := filepath.Join(t.TempDir(), "env")

	claude := sessionInit(t, opts, hookInput("s1"), []string{"CLAUDE_ENV_FILE=" + file}, "CLAUDE")
	if claude.Code != 0 || claude.Stdout != "" || claude.Stderr != "" {
		t.Errorf("CLAUDE = exit %d, stdout %q, stderr %q; want a silent success", claude.Code, claude.Stdout, claude.Stderr)
	}
	if got := fileContent(t, file); got != "export AGTK_SESSION_ID=s1\n" {
		t.Errorf("CLAUDE_ENV_FILE = %q", got)
	}

	file = filepath.Join(t.TempDir(), "env")
	gha := sessionInit(t, opts, "", []string{"GITHUB_ENV=" + file, "GITHUB_RUN_ID=42"}, "GHA")
	if gha.Code != 0 || gha.Stdout != "" || gha.Stderr != "" {
		t.Errorf("GHA = exit %d, stdout %q, stderr %q; want a silent success", gha.Code, gha.Stdout, gha.Stderr)
	}
	if got := fileContent(t, file); got != "AGTK_SESSION_ID=42\n" {
		t.Errorf("GITHUB_ENV = %q", got)
	}

	shell := sessionInit(t, opts, "", nil, "SHELL")
	if shell.Code != 0 || shell.Stderr != "" || !regexp.MustCompile(`^export AGTK_SESSION_ID=[A-Za-z0-9._:-]+\n$`).MatchString(shell.Stdout) {
		t.Errorf("SHELL = exit %d, stdout %q, stderr %q; want one export line", shell.Code, shell.Stdout, shell.Stderr)
	}
	given := sessionInit(t, opts, "", nil, "SHELL", "mine")
	if given.Code != 0 || given.Stdout != "export AGTK_SESSION_ID=mine\n" {
		t.Errorf("SHELL mine = exit %d, stdout %q", given.Code, given.Stdout)
	}
}

func TestSessionInitFailuresLeaveStdoutEmpty(t *testing.T) {
	opts := binaryOptions{Config: noDaemonConfig(t)}
	file := filepath.Join(t.TempDir(), "env")
	claudeEnv := []string{"CLAUDE_ENV_FILE=" + file}
	ghaEnv := []string{"GITHUB_ENV=" + file, "GITHUB_RUN_ID=42"}
	for _, tc := range []struct {
		name  string
		args  []string
		stdin string
		env   []string
		code  int
		names string
	}{
		{"no CLAUDE_ENV_FILE", []string{"CLAUDE"}, hookInput("s1"), nil, 1, "CLAUDE_ENV_FILE"},
		{"unreadable hook input", []string{"CLAUDE"}, "{", claudeEnv, 1, "hook input"},
		{"bad id from the hook", []string{"CLAUDE"}, hookInput("a b"), claudeEnv, 1, "invalid id"},
		{"no GITHUB_ENV", []string{"GHA"}, "", []string{"GITHUB_RUN_ID=42"}, 1, "GITHUB_ENV"},
		{"no GITHUB_RUN_ID", []string{"GHA"}, "", []string{"GITHUB_ENV=" + file}, 1, "GITHUB_RUN_ID"},
		{"no source", nil, "", claudeEnv, usageErrorExit, ""},
		{"unknown source", []string{"claude"}, "", claudeEnv, usageErrorExit, "unknown source"},
		{"a third argument", []string{"GHA", "s1", "s2"}, "", ghaEnv, usageErrorExit, ""},
		{"an empty id", []string{"GHA", ""}, "", ghaEnv, usageErrorExit, "invalid id"},
		{"a bad id", []string{"CLAUDE", "a;b"}, hookInput("s1"), claudeEnv, usageErrorExit, "invalid id"},
	} {
		run := sessionInit(t, opts, tc.stdin, tc.env, tc.args...)
		if run.Code != tc.code || run.Stdout != "" || !strings.Contains(run.Stderr, tc.names) || run.Stderr == "" {
			t.Errorf("%s = exit %d, stdout %q, stderr %q; want exit %d naming %q", tc.name, run.Code, run.Stdout, run.Stderr, tc.code, tc.names)
		}
		if got := fileContent(t, file); got != "" {
			t.Errorf("%s wrote %q", tc.name, got)
		}
	}
}

func TestSessionInitDoesNotWaitOnATerminal(t *testing.T) {
	var out, errBuf bytes.Buffer
	env := isolatedEnv(t, t.TempDir(), strings.NewReader(hookInput("s1")), &out, &errBuf)
	env.Terminal = func(spec.Stream) bool { return true }
	code := cli.ExecuteApp(cli.Options{Env: env}, []string{"session", "init", "CLAUDE"})
	if code != 1 || out.String() != "" || !strings.Contains(errBuf.String(), "terminal") {
		t.Errorf("exit %d, stdout %q, stderr %q; want exit 1 naming the terminal", code, out.String(), errBuf.String())
	}
}

func TestSessionInitSetsTheIDWhenTheConfigDoesNotLoad(t *testing.T) {
	// Several problems, which the loader reports on a line each.
	opts := binaryOptions{Config: "usage:\n  collector_port: 0\n  outbox_max_bytes: -1\nbogus: 1\n"}
	file := filepath.Join(t.TempDir(), "env")
	run := sessionInit(t, opts, hookInput("s1"), []string{"CLAUDE_ENV_FILE=" + file}, "CLAUDE")
	if run.Code != 0 || run.Stdout != "" || strings.Count(run.Stderr, "\n") != 1 || !strings.Contains(run.Stderr, "bogus") {
		t.Errorf("exit %d, stdout %q, stderr %q; want exit 0 and one line naming the problem", run.Code, run.Stdout, run.Stderr)
	}
	if got := fileContent(t, file); got != "export AGTK_SESSION_ID=s1\n" {
		t.Errorf("CLAUDE_ENV_FILE = %q", got)
	}
}

// sessionDaemon is a running collector and the ingest requests it has sent.
type sessionDaemon struct {
	*monitorHome
	mu   sync.Mutex
	sent strings.Builder
}

func startSessionDaemon(t *testing.T) *sessionDaemon {
	t.Helper()
	d := &sessionDaemon{}
	ingest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.sent.Write(body)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(ingest.Close)
	// Registered after ingest, so the collector stops before its endpoint does.
	d.monitorHome = newMonitorHome(t)
	d.opts.Token = ingestToken(t, ingest.URL).String()
	if start := d.run(t, "start"); start.Code != 0 {
		t.Fatalf("monitor start exited %d: %s", start.Code, start.Stderr)
	}
	return d
}

type tableEntry struct {
	Project               string `json:"project"`
	MonitoringEnvironment string `json:"monitoring_environment"`
	ParentSessionID       string `json:"parent_session_id"`
}

func (d *sessionDaemon) sessions(t *testing.T) map[string]tableEntry {
	t.Helper()
	var doc struct {
		Sessions map[string]tableEntry `json:"sessions"`
	}
	if raw := fileContent(t, filepath.Join(d.state, "sessions.json")); raw != "" {
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			t.Fatal(err)
		}
	}
	return doc.Sessions
}

// export posts an api_request event of session to the collector and waits for
// its row to reach ingest.
func (d *sessionDaemon) export(t *testing.T, session string) string {
	t.Helper()
	var port int
	if _, err := fmt.Sscanf(d.opts.Config, "usage:\n  collector_port: %d", &port); err != nil {
		t.Fatal(err)
	}
	attr := func(k, v string) string { return `{"key":"` + k + `","value":{"stringValue":"` + v + `"}}` }
	logs := `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"attributes":[` + strings.Join([]string{
		attr("event.name", "api_request"),
		attr("request_id", "req-1"),
		attr("session.id", session),
		attr("event.timestamp", time.Now().UTC().Format(time.RFC3339)),
		attr("model", "claude-haiku-4-5-20251001"),
		`{"key":"input_tokens","value":{"intValue":"7"}}`,
	}, ",") + `]}]}]}]}`
	resp, err := http.Post(fmt.Sprintf("http://127.0.0.1:%d/v1/logs", port), "application/json", strings.NewReader(logs))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		d.mu.Lock()
		sent := d.sent.String()
		d.mu.Unlock()
		if strings.Contains(sent, "req-1") {
			return sent
		}
		if time.Now().After(deadline) {
			t.Fatalf("the event of %s was not forwarded", session)
		}
	}
}

func TestSessionInitRegistersWithTheCollector(t *testing.T) {
	d := startSessionDaemon(t)
	file := filepath.Join(t.TempDir(), "env")
	env := []string{"CLAUDE_ENV_FILE=" + file, "CLAUDE_CODE_REMOTE=true", "AGTK_PROJECT=proj"}
	claude := func(id string, extra ...string) {
		t.Helper()
		run := sessionInit(t, d.opts, hookInput(id), append(env, extra...), "CLAUDE")
		if run.Code != 0 || run.Stdout != "" || run.Stderr != "" {
			t.Fatalf("exit %d, stdout %q, stderr %q; want a silent success", run.Code, run.Stdout, run.Stderr)
		}
	}

	claude("s1", "AGTK_SESSION_ID=p1")
	want := tableEntry{Project: "proj", MonitoringEnvironment: "CLAUDE_CLOUD", ParentSessionID: "p1"}
	if got := d.sessions(t)["s1"]; got != want {
		t.Errorf("s1 = %+v, want %+v", got, want)
	}
	if sent := d.export(t, "s1"); !strings.Contains(sent, `"session_id":"s1"`) || !strings.Contains(sent, `"parent_session_id":"p1"`) {
		t.Errorf("forwarded %q, want the row of s1 with parent p1", sent)
	}

	// Resume keeps the id and the file.
	claude("s1")
	if got := fileContent(t, file); got != strings.Repeat("export AGTK_SESSION_ID=s1\n", 2) {
		t.Errorf("after resume CLAUDE_ENV_FILE = %q", got)
	}
	if got := d.sessions(t)["s1"]; got != want {
		t.Errorf("after resume s1 = %+v, want %+v", got, want)
	}

	// /clear gives a new id and a new, empty file.
	file = filepath.Join(t.TempDir(), "env")
	env[0] = "CLAUDE_ENV_FILE=" + file
	claude("s2")
	if got := fileContent(t, file); got != "export AGTK_SESSION_ID=s2\n" {
		t.Errorf("after /clear CLAUDE_ENV_FILE = %q", got)
	}
	if got, ok := d.sessions(t)["s2"]; !ok || got.ParentSessionID != "" {
		t.Errorf("after /clear s2 = %+v, %v; want it registered with no parent", got, ok)
	}
}

func TestSessionInitRegistersOnThePortOfTheEnvironmentVariable(t *testing.T) {
	d := startSessionDaemon(t)
	var port int
	if _, err := fmt.Sscanf(d.opts.Config, "usage:\n  collector_port: %d", &port); err != nil {
		t.Fatal(err)
	}
	opts := d.opts
	opts.Config = noDaemonConfig(t)
	run := sessionInit(t, opts, "", []string{fmt.Sprintf("AGTK_USAGE_COLLECTOR_PORT=%d", port)}, "SHELL", "s1")
	if _, ok := d.sessions(t)["s1"]; run.Code != 0 || !ok {
		t.Errorf("exit %d, stderr %q, registered %v; want s1 registered", run.Code, run.Stderr, ok)
	}
}

func TestSessionInitRegistersWhenTheVariableCannotBeWritten(t *testing.T) {
	d := startSessionDaemon(t)
	run := sessionInit(t, d.opts, hookInput("s1"), nil, "CLAUDE")
	if _, ok := d.sessions(t)["s1"]; run.Code != 1 || run.Stdout != "" || !ok {
		t.Errorf("exit %d, stdout %q, stderr %q, registered %v; want exit 1 with s1 registered", run.Code, run.Stdout, run.Stderr, ok)
	}
}

func TestSessionInitReportsARefusedRegistrationOnOneLine(t *testing.T) {
	d := startSessionDaemon(t)
	file := filepath.Join(t.TempDir(), "env")
	run := sessionInit(t, d.opts, hookInput("s1"), []string{"CLAUDE_ENV_FILE=" + file, "AGTK_MONITORING_ENVIRONMENT=no\twhere"}, "CLAUDE")
	if run.Code != 0 || run.Stdout != "" || strings.Count(run.Stderr, "\n") != 1 || !strings.Contains(run.Stderr, `"no\twhere"`) {
		t.Errorf("exit %d, stdout %q, stderr %q; want exit 0 and one line quoting the value", run.Code, run.Stdout, run.Stderr)
	}
	if got := fileContent(t, file); got != "export AGTK_SESSION_ID=s1\n" {
		t.Errorf("CLAUDE_ENV_FILE = %q", got)
	}
	if got := d.sessions(t); len(got) != 0 {
		t.Errorf("a refused session is in the table: %+v", got)
	}
}

func TestSessionInitReportsAFailedRegistrationOnOneLine(t *testing.T) {
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/identity" {
			_, _ = io.WriteString(w, `{"daemon":"agtk-collector"}`)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(daemon.Close)
	opts := binaryOptions{Config: fmt.Sprintf("usage:\n  collector_port: %d\n", daemon.Listener.Addr().(*net.TCPAddr).Port)}
	run := sessionInit(t, opts, "", nil, "SHELL", "s1")
	if run.Code != 0 || run.Stdout != "export AGTK_SESSION_ID=s1\n" || strings.Count(run.Stderr, "\n") != 1 || !strings.Contains(run.Stderr, "500") {
		t.Errorf("exit %d, stdout %q, stderr %q; want exit 0 and one line naming the status", run.Code, run.Stdout, run.Stderr)
	}
}
