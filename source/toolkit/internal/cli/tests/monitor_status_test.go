package tests

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

const heldEmail = "held-row@example.com"

// statusIngest accepts the empty batch a status sends and answers every batch
// with rows with rowStatus, or accepts it too when that is 200.
func statusIngest(t *testing.T, probeStatus, rowStatus int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		status := rowStatus
		if bytes.Contains(body, []byte(`"rows":[]`)) {
			status = probeStatus
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		_, _ = io.WriteString(w, `{"schema_version":1,"accepted":0,"rejected":[],"token":{"state":"active","expires_at":null}}`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// statusHome is a monitorHome whose ingest token, given in the environment so
// that a run can go without it, names endpoint. extra is added under usage in
// config.yaml.
func statusHome(t *testing.T, endpoint, extra string) *monitorHome {
	t.Helper()
	h := newMonitorHome(t)
	token := ingestToken(t, endpoint).String()
	h.opts.Token, h.secret = "", secretOf(token)
	h.opts.Env = []string{usagetoken.EnvVar + "=" + token}
	h.opts.Config += extra
	return h
}

func (h *monitorHome) port(t *testing.T) string {
	t.Helper()
	_, port, ok := strings.Cut(strings.Split(h.opts.Config, "\n")[1], "collector_port: ")
	if !ok {
		t.Fatalf("no port in %q", h.opts.Config)
	}
	return port
}

func stateFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if os.IsNotExist(err) && path == dir {
			return nil
		}
		files = append(files, path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// status runs `monitor status`, checking what holds of every run: the exit
// code, the parts of the report, that no secret, email or working directory is
// printed and that the state directory holds the same files afterwards.
func status(t *testing.T, h *monitorHome, opts binaryOptions, code int, want ...string) string {
	t.Helper()
	dir := filepath.Join(opts.Home, ".state", "agentic-toolkit", "usage")
	before := stateFiles(t, dir)
	run := runBinaryWith(t, opts, "monitor", "status")
	if after := stateFiles(t, dir); !slices.Equal(before, after) {
		t.Errorf("status changed the state directory from %q to %q", before, after)
	}
	if run.Code != code || run.Stderr != "" {
		t.Errorf("status = exit %d, stderr %q; want exit %d\n%s", run.Code, run.Stderr, code, run.Stdout)
	}
	for _, part := range want {
		if !strings.Contains(run.Stdout, part) {
			t.Errorf("status does not say %q:\n%s", part, run.Stdout)
		}
	}
	for _, secret := range []string{h.secret, heldEmail, "held-cwd"} {
		if strings.Contains(run.Stdout+run.Stderr, secret) {
			t.Errorf("status printed %q:\n%s", secret, run.Stdout)
		}
	}
	return run.Stdout
}

func mustRun(t *testing.T, h *monitorHome, args ...string) {
	t.Helper()
	if run := runBinaryWith(t, h.opts, args...); run.Code != 0 {
		t.Fatalf("%s exited %d: %s", strings.Join(args, " "), run.Code, run.Stderr)
	}
}

// exportRow registers a session and posts one request of it to the collector,
// returning once the forward it causes is stamped in flush.json.
func exportRow(t *testing.T, h *monitorHome) {
	t.Helper()
	mustRun(t, h, "session", "init", "SHELL", "sess-row")
	body := `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"attributes":[` +
		`{"key":"event.name","value":{"stringValue":"api_request"}},` +
		`{"key":"request_id","value":{"stringValue":"req-1"}},` +
		`{"key":"session.id","value":{"stringValue":"sess-row"}},` +
		`{"key":"event.timestamp","value":{"stringValue":"2026-12-20T09:00:00Z"}},` +
		`{"key":"model","value":{"stringValue":"claude-haiku-4-5-20251001"}},` +
		`{"key":"user.email","value":{"stringValue":"` + heldEmail + `"}},` +
		`{"key":"input_tokens","value":{"intValue":"7"}}]}]}]}]}`
	resp, err := http.Post("http://127.0.0.1:"+h.port(t)+"/v1/logs", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	flush := filepath.Join(h.opts.Home, ".state", "agentic-toolkit", "usage", "flush.json")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(flush); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no forward was stamped; the export was answered %d", resp.StatusCode)
		}
	}
}

func TestMonitorStatusOfAWorkingCollectorExitsZero(t *testing.T) {
	t.Parallel()
	h := statusHome(t, statusIngest(t, http.StatusOK, http.StatusUnauthorized), "")
	mustRun(t, h, "monitor", "start")

	cwd := filepath.Join(t.TempDir(), "held-cwd", "proj")
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	claude := h.opts
	claude.Env = append(slices.Clone(h.opts.Env), "CLAUDE_PROJECT_DIR="+cwd, "CLAUDE_ENV_FILE="+filepath.Join(t.TempDir(), "env"))
	if run := runBinaryWith(t, claude, "session", "init", "CLAUDE", "sess-silent"); run.Code != 0 {
		t.Fatalf("session init exited %d: %s", run.Code, run.Stderr)
	}
	// The row the service refuses stays in the outbox.
	exportRow(t, h)

	out := status(t, h, h.opts, 0,
		"collector: running, port "+h.port(t), "collector version: agtk ", "ingest token: key id k1, active", "outbox: 1 batches, 1 rows",
		"registered sessions seen in the last 24 hours: 2",
		"last successful forward: none recorded", "last failed forward: 2", "(a large number is normal): 0",
		"warning: no telemetry yet from session sess-silent (project ", "agtk monitor init",
		"warning: the last forward failed", "verdict: collection works (warnings: 2)")
	if n := strings.Count(out, "sess-silent"); n != 1 {
		t.Errorf("the silent session is named %d times:\n%s", n, out)
	}

	// The same state with no daemon: the row, its email included, is still held.
	mustRun(t, h, "monitor", "stop")
	status(t, h, h.opts, 8, "collector: not listening", "outbox: 1 batches, 1 rows",
		"problem: no collector listens", "next: `agtk monitor start`", "verdict: action needed")
}

func TestMonitorStatusWithNoDaemonLeavesAMissingStateDirectoryMissing(t *testing.T) {
	t.Parallel()
	h := statusHome(t, statusIngest(t, http.StatusOK, http.StatusOK), "")
	status(t, h, h.opts, 8, "problem: no collector listens", "agtk monitor start")
	if _, err := os.Stat(filepath.Join(h.opts.Home, ".state")); !os.IsNotExist(err) {
		t.Errorf("status created the state directory: %v", err)
	}
}

func TestMonitorStatusNamesTheLoginForARefusedToken(t *testing.T) {
	t.Parallel()
	h := statusHome(t, statusIngest(t, http.StatusUnauthorized, http.StatusUnauthorized), "")
	mustRun(t, h, "monitor", "start")
	status(t, h, h.opts, 8, "ingest token: key id k1, refused", "problem: the ingest service refuses the token", "agtk usage login")
}

func TestMonitorStatusNamesTheStartForADaemonWithAnotherToken(t *testing.T) {
	t.Parallel()
	h := statusHome(t, statusIngest(t, http.StatusOK, http.StatusOK), "")
	mustRun(t, h, "monitor", "start")

	other := h.opts
	token := ingestToken(t, statusIngest(t, http.StatusOK, http.StatusOK)).String()
	other.Env = []string{usagetoken.EnvVar + "=" + token}
	out := status(t, h, other, 8, "problem: the collector sends with another ingest token", "next: `agtk monitor start`")
	if strings.Contains(out, secretOf(token)) {
		t.Errorf("status printed its own token's secret:\n%s", out)
	}
}

// countRejected records n rows the ingest service refused in home's state.
func countRejected(t *testing.T, home string, n int64) {
	t.Helper()
	store, err := usagestate.Open(filepath.Join(home, ".state", "agentic-toolkit", "usage"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddCounters(usagestate.Counters{RejectedRows: n}); err != nil {
		t.Fatal(err)
	}
}

func TestMonitorStatusWarnsOfRowsTheServiceRefused(t *testing.T) {
	t.Parallel()
	h := statusHome(t, statusIngest(t, http.StatusOK, http.StatusOK), "")
	countRejected(t, h.opts.Home, 2)
	mustRun(t, h, "monitor", "start")
	status(t, h, h.opts, 0, "last failed forward: none recorded",
		"totals since the state directory was created:", "rows dropped because the outbox was full: 0",
		"rows rejected by the ingest service: 2", "events dropped as their session was not registered: 0",
		"warning: the ingest service refused 2 rows", "rejected.log", "verdict: collection works (warnings: 1)")
}

func TestMonitorStatusRefusesToJudgeTheCollectorOfAnotherStateDirectory(t *testing.T) {
	t.Parallel()
	h := statusHome(t, statusIngest(t, http.StatusOK, http.StatusOK), "")
	mustRun(t, h, "monitor", "start")

	other := h.opts
	other.Home = t.TempDir()
	countRejected(t, other.Home, 2)
	status(t, h, other, 8, "collector: running, port "+h.port(t),
		"problem: port "+h.port(t)+" is served by pid ", "which is not the collector ",
		"usage.collector_port to another port", "verdict: action needed (problems: 1, warnings: 0)")
}

func TestMonitorStatusNamesThePortSettingForAForeignListener(t *testing.T) {
	t.Parallel()
	other := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(other.Close)
	h := statusHome(t, statusIngest(t, http.StatusOK, http.StatusOK), "")
	_, port, _ := strings.Cut(other.URL, "127.0.0.1:")
	h.opts.Config = "usage:\n  collector_port: " + port + "\n"
	status(t, h, h.opts, 8, "collector: held by another program, port "+port, "usage.collector_port")
}

// A CI step that holds no token reads the daemon's own account of its forward.
func TestMonitorStatusShowsTheFailedForwardOfABoundZeroDaemonWithoutAToken(t *testing.T) {
	t.Parallel()
	h := statusHome(t, statusIngest(t, http.StatusOK, http.StatusUnauthorized), "  outbox_max_bytes: 0\n")
	mustRun(t, h, "monitor", "start")
	exportRow(t, h)

	bare := h.opts
	bare.Env = nil
	status(t, h, bare, 8, "collector outbox bound: 0 bytes", "ingest token: not checked here",
		"rows lost: 1", "problem: the collector's last forward failed: ", "401", "agtk usage login")
}

func TestMonitorStatusExitsOneOnAConfigThatDoesNotLoad(t *testing.T) {
	t.Parallel()
	run := runBinaryWith(t, binaryOptions{Config: "usage:\n  collector_port: 70000\n"}, "monitor", "status")
	if run.Code != 1 || run.Stdout != "" || !strings.Contains(run.Stderr, "usage.collector_port") {
		t.Errorf("status = exit %d, stdout %q, stderr %q; want exit 1 naming the key", run.Code, run.Stdout, run.Stderr)
	}
}

func TestMonitorStatusWithNothingToReportShowsTheExpiry(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"schema_version":1,"accepted":0,"rejected":[],"token":{"state":"active","expires_at":"2030-01-02T03:04:05Z"}}`)
	}))
	t.Cleanup(srv.Close)
	h := statusHome(t, srv.URL, "")
	mustRun(t, h, "monitor", "start")
	status(t, h, h.opts, 0, "ingest token expires: 2030-01-02T03:04:05Z\n", "\nverdict: collection works\n")
}

func TestMonitorStatusSaysThereIsNoToken(t *testing.T) {
	t.Parallel()
	h := statusHome(t, statusIngest(t, http.StatusOK, http.StatusOK), "")
	h.opts.Env = nil
	status(t, h, h.opts, 8, "ingest token: none\n", "problem: there is no ingest token here")
}

func TestMonitorStatusExitsOneWhenItCannotBeWorkedOut(t *testing.T) {
	t.Parallel()
	shared := t.TempDir()
	dir := filepath.Join(shared, "agentic-toolkit", "usage")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o770); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		env  []string
		want string
	}{
		"no home to find the state directory in": {[]string{"HOME=", "XDG_STATE_HOME="}, "locate home"},
		"a state directory others can write":     {[]string{"XDG_STATE_HOME=" + shared}, "writable by accounts other than its owner"},
	}
	for name, c := range cases {
		run := runBinaryWith(t, binaryOptions{Env: c.env}, "monitor", "status")
		if run.Code != 1 || run.Stdout != "" || !strings.Contains(run.Stderr, c.want) {
			t.Errorf("%s: status = exit %d, stdout %q, stderr %q; want exit 1 saying %q", name, run.Code, run.Stdout, run.Stderr, c.want)
		}
	}
}

func TestMonitorStatusHelpListsItsExitCodes(t *testing.T) {
	t.Parallel()
	run := runBinary(t, "monitor", "status", "--help")
	for _, part := range []string{"Exit codes:", "\n  0  ", "\n  1  ", "\n  2  ", "\n  8  "} {
		if run.Code != 0 || !strings.Contains(run.Stdout, part) {
			t.Errorf("status --help = exit %d, without %q:\n%s", run.Code, part, run.Stdout)
		}
	}
}
