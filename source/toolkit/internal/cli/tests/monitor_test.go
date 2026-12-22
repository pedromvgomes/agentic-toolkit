package tests

import (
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
