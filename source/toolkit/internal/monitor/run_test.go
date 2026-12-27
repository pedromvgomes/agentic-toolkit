package monitor

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/collector"
	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// runToken is a valid ingest token; no request leaves the test's Doer.
const runToken = "agtk_v1.aHR0cHM6Ly9leGFtcGxlLmNvbS9hZ3RrL3VzYWdl.k_Prefix-01.-wTctpcOTD0Yc95R_VpQ17tGszgxE2AmZcNQ7EC1-ZA.fgfoyz"

// refusingDoer fails every ingest request, so nothing reaches a network.
type refusingDoer struct{}

func (refusingDoer) Do(*http.Request) (*http.Response, error) {
	return nil, errors.New("no network in tests")
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := collector.Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func runConfig(t *testing.T, dir string, port int) RunConfig {
	t.Helper()
	tok, err := usagetoken.Parse(runToken)
	if err != nil {
		t.Fatal(err)
	}
	return RunConfig{
		Dir:            dir,
		Port:           port,
		Version:        "v9.9.9",
		RequestTimeout: time.Minute,
		OutboxMaxBytes: 1 << 20,
		Token:          tok,
		Doer:           refusingDoer{},
	}
}

// start runs cfg and returns a stop function that cancels it and returns Run's result.
func start(t *testing.T, cfg RunConfig) (stop func() error, done <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan error, 1)
	go func() { ch <- Run(ctx, cfg) }()
	t.Cleanup(cancel)
	return func() error {
		cancel()
		select {
		case err := <-ch:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("Run did not return")
			return nil
		}
	}, ch
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunServesIdentityWithItsPidAndRemovesThePidFileOnShutdown(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	stop, _ := start(t, runConfig(t, dir, port))

	waitFor(t, "the pid file", func() bool { _, _, err := ReadPid(dir); return err == nil })
	got := sessionreg.Probe(context.Background(), port)
	if got.Kind != sessionreg.Daemon || got.PID != os.Getpid() || got.Version != "v9.9.9" {
		t.Errorf("probe = %+v", got)
	}
	if pid, recorded, _ := ReadPid(dir); pid != os.Getpid() || recorded != port {
		t.Errorf("pid file holds pid %d, port %d, want port %d", pid, recorded, port)
	}

	if err := stop(); err != nil {
		t.Fatalf("Run = %v", err)
	}
	if _, err := os.Stat(PidPath(dir)); !os.IsNotExist(err) {
		t.Errorf("pid file survived shutdown: %v", err)
	}
}

func TestRunRecordsItsShutdownBound(t *testing.T) {
	for name, c := range map[string]struct {
		timeout, want time.Duration
	}{
		"from the request timeout": {0, ShutdownTimeoutFor(time.Minute)},
		"configured":               {1500 * time.Millisecond, 2 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			cfg := runConfig(t, dir, freePort(t))
			cfg.ShutdownTimeout = c.timeout
			stop, _ := start(t, cfg)
			waitFor(t, "the pid file", func() bool { _, _, err := ReadPid(dir); return err == nil })
			if _, _, bound, err := readRecord(dir); err != nil || bound != c.want {
				t.Errorf("recorded bound = %v, %v, want %v", bound, err, c.want)
			}
			if err := stop(); err != nil {
				t.Fatalf("Run = %v", err)
			}
		})
	}
}

func TestRunLeavesAnExistingPidFileAloneWhenThePortIsHeld(t *testing.T) {
	dir := t.TempDir()
	held, err := collector.Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := WritePid(dir, 4242, 47123, 0); err != nil {
		t.Fatal(err)
	}

	err = Run(context.Background(), runConfig(t, dir, held.Addr().(*net.TCPAddr).Port))
	if err == nil {
		t.Fatal("Run bound a port that is held")
	}
	if pid, _, err := ReadPid(dir); err != nil || pid != 4242 {
		t.Errorf("pid file = %d, %v", pid, err)
	}
}

func TestASecondRunOnTheStateDirectoryIsRefusedWithoutTouchingThePidFile(t *testing.T) {
	dir := t.TempDir()
	stop, _ := start(t, runConfig(t, dir, freePort(t)))
	waitFor(t, "the pid file", func() bool { _, _, err := ReadPid(dir); return err == nil })
	before, err := os.ReadFile(PidPath(dir))
	if err != nil {
		t.Fatal(err)
	}

	_, second := start(t, runConfig(t, dir, freePort(t)))
	select {
	case err := <-second:
		if err == nil || !strings.Contains(err.Error(), "already runs") || !strings.Contains(err.Error(), dir) {
			t.Errorf("second Run = %v, want a refusal naming %s", err, dir)
		}
	case <-time.After(10 * time.Second):
		t.Error("a second Run serves the same state directory")
	}
	if after, err := os.ReadFile(PidPath(dir)); err != nil || string(after) != string(before) {
		t.Errorf("pid file = %q, %v, want %q", after, err, before)
	}
	if held, err := CollectorRunning(dir); err != nil || !held {
		t.Errorf("the first collector's lock: held %v, %v", held, err)
	}

	if err := stop(); err != nil {
		t.Fatalf("Run = %v", err)
	}
	if held, err := CollectorRunning(dir); err != nil || held {
		t.Errorf("after the first collector exits: held %v, %v", held, err)
	}
}

func TestRunErrorsWhenShutdownOutlivesItsDeadline(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	cfg := runConfig(t, dir, port)
	cfg.ShutdownTimeout = 50 * time.Millisecond
	stop, _ := start(t, cfg)
	waitFor(t, "the pid file", func() bool { _, _, err := ReadPid(dir); return err == nil })

	// A request whose header never ends is in flight for as long as the
	// connection stays open.
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("POST /v1/logs HTTP/1.1\r\nHost: 127.0.0.1\r\n")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)

	err = stop()
	if err == nil || !strings.Contains(err.Error(), "shutdown") {
		t.Fatalf("Run = %v, want a shutdown error", err)
	}
	if _, err := os.Stat(PidPath(dir)); !os.IsNotExist(err) {
		t.Errorf("pid file survived: %v", err)
	}
}

func TestRunWithoutATokenServesNothing(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv(usagetoken.EnvVar, "")
	dir := t.TempDir()
	cfg := runConfig(t, dir, freePort(t))
	cfg.Token = usagetoken.Token{}
	if err := Run(context.Background(), cfg); !errors.Is(err, usagetoken.ErrNoToken) {
		t.Errorf("Run = %v, want ErrNoToken", err)
	}
}

func TestRunWithholdsTheResolvedTokenFromItsSubprocesses(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv(usagetoken.EnvVar, runToken)
	dir := t.TempDir()
	cfg := runConfig(t, dir, freePort(t))
	cfg.Token = usagetoken.Token{}
	stop, _ := start(t, cfg)
	waitFor(t, "the pid file", func() bool { _, _, err := ReadPid(dir); return err == nil })
	if _, set := os.LookupEnv(usagetoken.EnvVar); set {
		t.Errorf("%s is still set while the collector serves", usagetoken.EnvVar)
	}
	if err := stop(); err != nil {
		t.Fatalf("Run = %v", err)
	}
}

func TestRunRefusesANegativeOutboxBound(t *testing.T) {
	cfg := runConfig(t, t.TempDir(), freePort(t))
	cfg.OutboxMaxBytes = -1
	if err := Run(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "outbox bound") {
		t.Errorf("Run = %v, want the bound refused", err)
	}
}

func TestRunRefusesASymlinkedCollectorLock(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(t.TempDir(), CollectorLockPath(dir)); err != nil {
		t.Fatal(err)
	}
	if err := Run(context.Background(), runConfig(t, dir, freePort(t))); err == nil || !strings.Contains(err.Error(), CollectorLockPath(dir)) {
		t.Errorf("Run = %v, want an error naming the lock", err)
	}
}

func TestRunFreesThePortWhenItCannotRecordItsPid(t *testing.T) {
	dir := t.TempDir()
	blockPidPath(t, dir)
	port := freePort(t)
	if err := Run(context.Background(), runConfig(t, dir, port)); err == nil {
		t.Fatal("Run served without a pid file")
	}
	l, err := collector.Listen(port)
	if err != nil {
		t.Fatalf("the port is still held: %v", err)
	}
	_ = l.Close()
}
