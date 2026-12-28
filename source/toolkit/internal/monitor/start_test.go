package monitor

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

const (
	startVersion = "v0.34.0"
	startKeyID   = "k_current"
	startDest    = "sha256:current"
	startPort    = 47123
	oldPID       = 4242
	newPID       = 5151
)

// fakeWorld is the port, the processes and the spawner Start sees. A spawn
// records a collector of startVersion that answers after answerAfter further
// probes; a signalled daemon exits after aliveFor liveness checks and leaves
// the port quiet.
type fakeWorld struct {
	mu          sync.Mutex
	port        sessionreg.Result
	answerAfter int
	neverAnswer bool
	aliveFor    int
	tokenErr    error
	lockFree    bool // no collector holds the collector lock before a spawn

	dir       string
	pending   int // probes left before the spawned collector answers
	spawned   []*exec.Cmd
	signalled []int
	events    []string
	probes    int
}

func (w *fakeWorld) probe(context.Context, int) sessionreg.Result {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.probes++
	if len(w.spawned) > 0 && !w.neverAnswer {
		if w.pending > 0 {
			w.pending--
			return sessionreg.Result{Kind: sessionreg.None}
		}
		w.port = sessionreg.Result{Kind: sessionreg.Daemon, Version: startVersion, PID: newPID, KeyID: startKeyID, Destination: startDest}
	}
	return w.port
}

func (w *fakeWorld) spawn(cmd *exec.Cmd) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.events = append(w.events, "spawn")
	w.spawned = append(w.spawned, cmd)
	w.pending = w.answerAfter
	return WritePid(w.dir, newPID, startPort, 0)
}

func (w *fakeWorld) running(string) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.lockFree || len(w.spawned) > 0, nil
}

func (w *fakeWorld) signal(pid int, sig syscall.Signal) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if sig != syscall.SIGTERM {
		panic("unexpected signal " + sig.String())
	}
	w.signalled = append(w.signalled, pid)
	w.events = append(w.events, "signal")
	w.port = sessionreg.Result{Kind: sessionreg.None}
	return nil
}

func (w *fakeWorld) alive(int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.aliveFor > 0 {
		w.aliveFor--
		return true
	}
	if !slices.Contains(w.events, "exited") {
		w.events = append(w.events, "exited")
	}
	return false
}

func (w *fakeWorld) resolveToken() (string, string, error) { return startKeyID, startDest, w.tokenErr }

func (w *fakeWorld) config(dir string) StartConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.dir = dir
	return StartConfig{
		Dir:              dir,
		Port:             startPort,
		Version:          startVersion,
		Probe:            w.probe,
		ResolveToken:     w.resolveToken,
		Args:             []string{"agtk", "monitor", "run"},
		Spawn:            w.spawn,
		Signal:           w.signal,
		Alive:            w.alive,
		CollectorRunning: w.running,
		StopWait:         time.Second,
		StopPoll:         time.Millisecond,
		Wait:             time.Second,
		Poll:             time.Millisecond,
		LockBound:        5 * time.Second,
	}
}

func wantStartError(t *testing.T, err error, parts ...string) {
	t.Helper()
	var se *StartError
	if !errors.As(err, &se) {
		t.Fatalf("err = %v, want a *StartError", err)
	}
	for _, p := range parts {
		if !strings.Contains(err.Error(), p) {
			t.Errorf("error %q does not name %q", err, p)
		}
	}
}

func TestStartWithoutATokenSpawnsNothingAndNamesLogin(t *testing.T) {
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}, tokenErr: usagetoken.ErrNoToken}
	_, err := Start(context.Background(), w.config(t.TempDir()))
	wantStartError(t, err, "agtk usage login")
	if strings.Contains(err.Error(), "AGTK_USAGE_TOKEN") {
		t.Errorf("error %q names the token's environment variable", err)
	}
	if len(w.spawned) != 0 || w.probes != 0 {
		t.Errorf("spawned %d, probed %d times without a token", len(w.spawned), w.probes)
	}
}

func TestStartSpawnsOnceAndSucceedsOnlyWhenThisVersionAnswers(t *testing.T) {
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}, answerAfter: 3}
	out, err := Start(context.Background(), w.config(t.TempDir()))
	if err != nil || out.Message != "started (pid 5151)" {
		t.Fatalf("Start = %+v, %v", out, err)
	}
	if len(w.spawned) != 1 {
		t.Errorf("spawned %d times, want 1", len(w.spawned))
	}
	// One probe before the spawn, three unanswered, one answered.
	if w.probes != 5 {
		t.Errorf("probed %d times, want 5", w.probes)
	}
}

func TestStartLeavesACollectorOfThisVersionRunning(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, oldPID, startPort, 0); err != nil {
		t.Fatal(err)
	}
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.Daemon, Version: startVersion, PID: oldPID, KeyID: startKeyID, Destination: startDest}, aliveFor: 1 << 30}
	cfg := w.config(dir)
	cfg.CollectorRunning = func(string) (bool, error) { return true, nil }
	out, err := Start(context.Background(), cfg)
	if err != nil || out.Message != "already running" {
		t.Fatalf("Start = %+v, %v", out, err)
	}
	if len(w.spawned) != 0 || len(w.signalled) != 0 {
		t.Errorf("spawned %d, signalled %v", len(w.spawned), w.signalled)
	}
}

func TestStartRefusesAMatchingListenerThisStateDirectoryDoesNotRecord(t *testing.T) {
	for name, c := range map[string]struct {
		pid, port int // the record; pid 0 is none
		lockFree  bool
	}{
		"no record":    {},
		"another pid":  {pid: newPID, port: startPort},
		"another port": {pid: oldPID, port: 40001},
		"lock free":    {pid: oldPID, port: startPort, lockFree: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if c.pid != 0 {
				if err := WritePid(dir, c.pid, c.port, 0); err != nil {
					t.Fatal(err)
				}
			}
			w := &fakeWorld{
				port:     sessionreg.Result{Kind: sessionreg.Daemon, Version: startVersion, PID: oldPID, KeyID: startKeyID, Destination: startDest},
				aliveFor: 5,
				lockFree: c.lockFree,
			}
			_, err := Start(context.Background(), w.config(dir))
			wantStartError(t, err, "47123", "4242", PidPath(dir), "nothing signalled", "usage.collector_port")
			if len(w.spawned) != 0 || len(w.signalled) != 0 {
				t.Errorf("spawned %d, signalled %v", len(w.spawned), w.signalled)
			}
		})
	}
}

func TestStartReplacesACollectorOfAnotherVersionOnlyOnceItHasExited(t *testing.T) {
	for _, old := range []string{"v0.33.0", "v1.0.0", "v0.33.1-0.20261221120000-abcdef123456-dirty"} {
		t.Run(old, func(t *testing.T) {
			dir := t.TempDir()
			if err := WritePid(dir, oldPID, startPort, 0); err != nil {
				t.Fatal(err)
			}
			w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.Daemon, Version: old, PID: oldPID}, aliveFor: 5}
			out, err := Start(context.Background(), w.config(dir))
			if err != nil || out.Message != "started (pid 5151)" {
				t.Fatalf("Start = %+v, %v", out, err)
			}
			if !slices.Equal(w.signalled, []int{oldPID}) {
				t.Errorf("signalled %v, want [%d]", w.signalled, oldPID)
			}
			if want := []string{"signal", "exited", "spawn"}; !slices.Equal(w.events, want) {
				t.Errorf("events %v, want %v: the replacement overlapped its predecessor", w.events, want)
			}
		})
	}
}

func TestStartReplacesACollectorSendingWithAnotherToken(t *testing.T) {
	for name, old := range map[string]sessionreg.Result{
		"key id":      {KeyID: "k_old", Destination: startDest},
		"destination": {KeyID: startKeyID, Destination: "sha256:old"},
		"unreported":  {},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := WritePid(dir, oldPID, startPort, 0); err != nil {
				t.Fatal(err)
			}
			old.Kind, old.Version, old.PID = sessionreg.Daemon, startVersion, oldPID
			w := &fakeWorld{port: old, aliveFor: 5}
			out, err := Start(context.Background(), w.config(dir))
			if err != nil || out.Message != "started (pid 5151)" {
				t.Fatalf("Start = %+v, %v", out, err)
			}
			if want := []string{"signal", "exited", "spawn"}; !slices.Equal(w.events, want) {
				t.Errorf("events %v, want %v", w.events, want)
			}
		})
	}
}

func TestStartReplacesACollectorRecordedOnAnotherPort(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, oldPID, 40001, 0); err != nil {
		t.Fatal(err)
	}
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}, aliveFor: 5}
	cfg := w.config(dir)
	cfg.Probe = func(ctx context.Context, port int) sessionreg.Result {
		if port == 40001 {
			return sessionreg.Result{Kind: sessionreg.Daemon, Version: startVersion, PID: oldPID, KeyID: startKeyID, Destination: startDest}
		}
		return w.probe(ctx, port)
	}
	out, err := Start(context.Background(), cfg)
	if err != nil || out.Message != "started (pid 5151)" {
		t.Fatalf("Start = %+v, %v", out, err)
	}
	if !slices.Equal(w.signalled, []int{oldPID}) {
		t.Errorf("signalled %v, want [%d]", w.signalled, oldPID)
	}
	if want := []string{"signal", "exited", "spawn"}; !slices.Equal(w.events, want) {
		t.Errorf("events %v, want %v", w.events, want)
	}
}

func TestStartWaitsForADrainingCollectorBeforeSpawning(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, oldPID, startPort, 0); err != nil {
		t.Fatal(err)
	}
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}, aliveFor: 5}
	out, err := Start(context.Background(), w.config(dir))
	if err != nil || out.Message != "started (pid 5151)" {
		t.Fatalf("Start = %+v, %v", out, err)
	}
	if want := []string{"exited", "spawn"}; !slices.Equal(w.events, want) {
		t.Errorf("events %v, want %v: the replacement overlapped a draining collector", w.events, want)
	}
}

func TestStartSpawnsNothingWhileADrainingCollectorOutlivesTheWait(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, oldPID, startPort, 0); err != nil {
		t.Fatal(err)
	}
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}, aliveFor: 1 << 30}
	cfg := w.config(dir)
	cfg.StopWait = 30 * time.Millisecond
	_, err := Start(context.Background(), cfg)
	wantStartError(t, err, "4242", PidPath(dir), "left running")
	if len(w.spawned) != 0 || len(w.signalled) != 0 {
		t.Errorf("spawned %d, signalled %v", len(w.spawned), w.signalled)
	}
}

func TestStartIgnoresARecordWhosePidBelongsToAnUnrelatedProcess(t *testing.T) {
	for name, port := range map[string]int{"this port": startPort, "another port": 40001} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := WritePid(dir, oldPID, port, 0); err != nil {
				t.Fatal(err)
			}
			w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}, aliveFor: 1 << 30, lockFree: true}
			out, err := Start(context.Background(), w.config(dir))
			if err != nil || out.Message != "started (pid 5151)" {
				t.Fatalf("Start = %+v, %v", out, err)
			}
			if checks := 1<<30 - w.aliveFor; checks != 1 {
				t.Errorf("liveness checked %d times, want 1: start waited for an unrelated process", checks)
			}
			if len(w.signalled) != 0 {
				t.Errorf("signalled %v", w.signalled)
			}
		})
	}
}

func TestStartFailsWhenTheListenerIsNotTheRecordedCollector(t *testing.T) {
	for name, c := range map[string]struct {
		pid, port int // the record after the spawn; pid 0 is none
		lockFree  bool
	}{
		"no record":    {},
		"another pid":  {pid: oldPID, port: startPort},
		"another port": {pid: newPID, port: 40001},
		"lock free":    {pid: newPID, port: startPort, lockFree: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}}
			cfg := w.config(dir)
			cfg.Wait = 30 * time.Millisecond
			cfg.CollectorRunning = func(string) (bool, error) { return !c.lockFree, nil }
			cfg.Spawn = func(cmd *exec.Cmd) error {
				if err := w.spawn(cmd); err != nil {
					return err
				}
				if c.pid == 0 {
					return RemoveStalePid(dir)
				}
				return WritePid(dir, c.pid, c.port, 0)
			}
			_, err := Start(context.Background(), cfg)
			wantStartError(t, err, LogPath(dir))
		})
	}
}

func TestStartFailsWithoutSpawningWhenTheStopFails(t *testing.T) {
	// No pid file names the daemon, so the stop refuses to signal it.
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.Daemon, Version: "v0.33.0", PID: oldPID}}
	_, err := Start(context.Background(), w.config(t.TempDir()))
	wantStartError(t, err, "4242")
	var se *StopError
	if !errors.As(err, &se) {
		t.Errorf("err = %v, want the stop's *StopError wrapped", err)
	}
	if len(w.spawned) != 0 || len(w.signalled) != 0 {
		t.Errorf("spawned %d, signalled %v", len(w.spawned), w.signalled)
	}
}

func TestStartRefusesAForeignListener(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, oldPID, startPort, 0); err != nil {
		t.Fatal(err)
	}
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.Foreign}}
	_, err := Start(context.Background(), w.config(dir))
	wantStartError(t, err, "47123", "usage.collector_port")
	if len(w.spawned) != 0 || len(w.signalled) != 0 {
		t.Errorf("spawned %d, signalled %v", len(w.spawned), w.signalled)
	}
}

func TestStartNamesTheLogAndLeavesTheChildRunningWhenItNeverAnswers(t *testing.T) {
	dir := t.TempDir()
	var child *exec.Cmd
	cfg := StartConfig{
		Dir:          dir,
		Port:         startPort,
		Version:      startVersion,
		Probe:        func(context.Context, int) sessionreg.Result { return sessionreg.Result{Kind: sessionreg.None} },
		ResolveToken: func() (string, string, error) { return startKeyID, startDest, nil },
		Args:         []string{"sleep", "60"},
		Spawn: func(cmd *exec.Cmd) error {
			child = cmd
			return cmd.Start()
		},
		Wait: 30 * time.Millisecond,
		Poll: time.Millisecond,
	}
	_, err := Start(context.Background(), cfg)
	if child == nil || child.Process == nil {
		t.Skipf("sleep unavailable: %v", err)
	}
	reaped := make(chan struct{})
	go func() { _ = child.Wait(); close(reaped) }()
	t.Cleanup(func() { _ = child.Process.Kill(); <-reaped })

	wantStartError(t, err, LogPath(dir))
	select {
	case <-reaped:
		t.Fatal("the child was killed")
	case <-time.After(20 * time.Millisecond):
	}
}

func TestStartSpawnsThisExecutableDetachedWithTheLogAndARestrictedEnvironment(t *testing.T) {
	passed := []string{"HOME", "HTTPS_PROXY", "AGTK_USAGE_REQUEST_TIMEOUT", usagetoken.EnvVar}
	dropped := []string{"GH_TOKEN", "GITHUB_TOKEN", "AGTK_SIGNING_KEY_B64"}
	for _, name := range slices.Concat(passed, dropped) {
		t.Setenv(name, "value-of-"+name)
	}
	dir := t.TempDir()
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}}
	cfg := w.config(dir)
	cfg.Args = nil
	if _, err := Start(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if len(w.spawned) != 1 {
		t.Fatalf("spawned %d times", len(w.spawned))
	}
	cmd := w.spawned[0]
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Path != exe || !slices.Equal(cmd.Args[1:], []string{"monitor", "run"}) {
		t.Errorf("command = %s %v", cmd.Path, cmd.Args)
	}
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid {
		t.Errorf("SysProcAttr = %+v, want Setsid", cmd.SysProcAttr)
	}
	if f, ok := cmd.Stdin.(*os.File); !ok || f.Name() != os.DevNull {
		t.Errorf("stdin = %v, want %s", cmd.Stdin, os.DevNull)
	}
	for name, out := range map[string]any{"stdout": cmd.Stdout, "stderr": cmd.Stderr} {
		if f, ok := out.(*os.File); !ok || f.Name() != LogPath(dir) {
			t.Errorf("%s = %v, want %s", name, out, LogPath(dir))
		}
	}
	for _, name := range passed {
		if !slices.Contains(cmd.Env, name+"=value-of-"+name) {
			t.Errorf("%s did not reach the collector", name)
		}
	}
	for _, name := range dropped {
		if slices.ContainsFunc(cmd.Env, func(e string) bool { return strings.HasPrefix(e, name+"=") }) {
			t.Errorf("%s reached the collector", name)
		}
	}
	if fi, err := os.Stat(LogPath(dir)); err != nil || fi.Mode().Perm() != fileMode {
		t.Errorf("log = %v, %v", fi, err)
	}
}

func TestCollectorEnvKeepsOnlyWhatTheCollectorNeeds(t *testing.T) {
	kept := []string{
		"HOME=/h", "PATH=/bin", "TMPDIR=/tmp",
		"XDG_CONFIG_HOME=/c", "XDG_STATE_HOME=/s", "AGTK_HOME=/a",
		"HTTP_PROXY=a", "HTTPS_PROXY=b", "NO_PROXY=c",
		"http_proxy=d", "https_proxy=e", "no_proxy=f",
		"SSL_CERT_FILE=/f", "SSL_CERT_DIR=/d",
		"AGTK_USAGE_COLLECTOR_PORT=1",
	}
	dropped := []string{"GH_TOKEN=x", "AGTK_SIGNING_KEY_B64=x", "AGTK_GH_USER=x", "HOMEBREW_PREFIX=/x", "MY_AGTK_USAGE_X=x"}
	if got := collectorEnv(slices.Concat(dropped, kept)); !slices.Equal(got, kept) {
		t.Errorf("collectorEnv = %v, want %v", got, kept)
	}
	if got := collectorEnv(dropped); got == nil || len(got) != 0 {
		t.Errorf("collectorEnv = %#v, want empty and not nil: a nil Env inherits everything", got)
	}
}

func TestStartReleasesARealChild(t *testing.T) {
	truePath, err := exec.LookPath("true")
	if err != nil {
		t.Skipf("true unavailable: %v", err)
	}
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}}
	cfg := w.config(t.TempDir())
	cfg.Args = []string{truePath}
	var started *exec.Cmd
	cfg.Spawn = func(cmd *exec.Cmd) error {
		started = cmd
		if err := startDetached(cmd); err != nil {
			return err
		}
		return w.spawn(cmd)
	}
	if out, err := Start(context.Background(), cfg); err != nil || out.Message != "started (pid 5151)" {
		t.Fatalf("Start = %+v, %v", out, err)
	}
	if started.Process == nil || started.Process.Pid != -1 {
		t.Errorf("the child was not released: %+v", started.Process)
	}
}

func TestConcurrentStartsSpawnOneCollector(t *testing.T) {
	dir := t.TempDir()
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}, answerAfter: 5}
	var wg sync.WaitGroup
	outs := make([]string, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			out, err := Start(context.Background(), w.config(dir))
			outs[i], errs[i] = out.Message, err
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(w.spawned) != 1 {
		t.Errorf("spawned %d collectors, want 1", len(w.spawned))
	}
	slices.Sort(outs)
	if want := []string{"already running", "started (pid 5151)"}; !slices.Equal(outs, want) {
		t.Errorf("outcomes %v, want %v", outs, want)
	}
}

func TestStartKeepsTheRegisteredSessionsAcrossAReplacement(t *testing.T) {
	dir := t.TempDir()
	store, err := usagestate.Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	sess := usagestate.Session{Project: "p", Repo: "o/r", MonitoringEnvironment: "local", LastSeen: time.Now().UTC().Truncate(time.Second)}
	if err := store.PutSession("s-1", sess); err != nil {
		t.Fatal(err)
	}
	if err := WritePid(dir, oldPID, startPort, 0); err != nil {
		t.Fatal(err)
	}

	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.Daemon, Version: "v0.33.0", PID: oldPID}, aliveFor: 3}
	if _, err := Start(context.Background(), w.config(dir)); err != nil {
		t.Fatal(err)
	}

	reopened, err := usagestate.Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := reopened.GetSession("s-1")
	if err != nil || !ok || !got.LastSeen.Equal(sess.LastSeen) || got.Repo != sess.Repo {
		t.Errorf("session after replacement = %+v, %v, %v", got, ok, err)
	}
}

func TestStartWithNoLockBoundWaitsForTheLock(t *testing.T) {
	dir := t.TempDir()
	release, err := Acquire(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	calls := releaseOnSleep(t, 1, release)
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}}
	cfg := w.config(dir)
	cfg.LockBound = 0
	cfg.Probe = func(ctx context.Context, port int) sessionreg.Result {
		if *calls == 0 {
			t.Error("probed while another command held the lock")
		}
		return w.probe(ctx, port)
	}
	if out, err := Start(context.Background(), cfg); err != nil || out.Message != "started (pid 5151)" {
		t.Fatalf("Start = %+v, %v, want it to outwait the lock's holder", out, err)
	}
	if *calls != 1 || w.probes == 0 {
		t.Errorf("waited %d times for the lock and probed %d times, want 1 and at least 1", *calls, w.probes)
	}
}

func TestStartGivesUpWhenTheLockStaysHeld(t *testing.T) {
	dir := t.TempDir()
	release, err := Acquire(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}}
	cfg := w.config(dir)
	cfg.LockBound = time.Millisecond
	_, err = Start(context.Background(), cfg)
	wantStartError(t, err)
	if !errors.Is(err, ErrBusy) {
		t.Errorf("err = %v, want ErrBusy", err)
	}
	if len(w.spawned) != 0 || w.probes != 0 {
		t.Errorf("spawned %d, probed %d times without the lock", len(w.spawned), w.probes)
	}
}

func TestStartRefusesAnUnrecordedCollectorBeforeStoppingTheOneOnAnotherPort(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, oldPID, 40001, 0); err != nil {
		t.Fatal(err)
	}
	// The listener on cfg.Port belongs to another state directory, so it cannot
	// be stopped from this one.
	w := &fakeWorld{aliveFor: 2}
	cfg := w.config(dir)
	cfg.Probe = func(_ context.Context, port int) sessionreg.Result {
		if port == 40001 {
			return sessionreg.Result{Kind: sessionreg.Daemon, Version: startVersion, PID: oldPID}
		}
		return sessionreg.Result{Kind: sessionreg.Daemon, Version: "v0.33.0", PID: 6161}
	}
	_, err := Start(context.Background(), cfg)
	wantStartError(t, err, "6161", "47123", PidPath(dir), "nothing signalled")
	if len(w.spawned) != 0 || len(w.signalled) != 0 {
		t.Errorf("spawned %d, signalled %v", len(w.spawned), w.signalled)
	}
	if pid, port, err := ReadPid(dir); err != nil || pid != oldPID || port != 40001 {
		t.Errorf("record = pid %d, port %d, %v, want pid %d on port 40001", pid, port, err, oldPID)
	}
}

func TestStartSpawnsNothingWhenTheCollectorLockCannotBeRead(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, oldPID, startPort, 0); err != nil {
		t.Fatal(err)
	}
	unreadable := errors.New("lock unreadable")
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}, aliveFor: 1}
	cfg := w.config(dir)
	cfg.CollectorRunning = func(string) (bool, error) { return false, unreadable }
	_, err := Start(context.Background(), cfg)
	wantStartError(t, err, "cannot tell whether a collector is running")
	if !errors.Is(err, unreadable) {
		t.Errorf("err = %v, want the lock's error", err)
	}
	if len(w.spawned) != 0 || w.probes != 0 {
		t.Errorf("spawned %d, probed %d times", len(w.spawned), w.probes)
	}
}

func TestStartSpawnsNothingWhenTheLockCannotBeReadToConfirmTheAnsweringCollector(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, oldPID, startPort, 0); err != nil {
		t.Fatal(err)
	}
	unreadable := errors.New("lock unreadable")
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.Daemon, Version: startVersion, PID: oldPID, KeyID: startKeyID, Destination: startDest}}
	cfg := w.config(dir)
	cfg.CollectorRunning = func(string) (bool, error) { return false, unreadable }
	_, err := Start(context.Background(), cfg)
	wantStartError(t, err, "cannot tell whether a collector is running")
	if strings.Contains(err.Error(), "nothing signalled") || !errors.Is(err, unreadable) {
		t.Errorf("err = %v, want the lock's error and not a foreign-collector refusal", err)
	}
	if len(w.spawned) != 0 || len(w.signalled) != 0 {
		t.Errorf("spawned %d, signalled %v", len(w.spawned), w.signalled)
	}
}

func TestAwaitStartedFailsWhenTheLockCannotBeReadToConfirmTheAnsweringCollector(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, newPID, startPort, 0); err != nil {
		t.Fatal(err)
	}
	unreadable := errors.New("lock unreadable")
	probe := func(context.Context, int) sessionreg.Result {
		return sessionreg.Result{Kind: sessionreg.Daemon, Version: startVersion, PID: newPID}
	}
	running := func(string) (bool, error) { return false, unreadable }
	cfg := StartConfig{Dir: dir, Port: startPort, Version: startVersion, Wait: time.Second, Poll: time.Millisecond}
	_, err := awaitStarted(context.Background(), cfg, probe, running)
	wantStartError(t, err, "monitor: cannot tell whether a collector is running")
	if !errors.Is(err, unreadable) {
		t.Errorf("err = %v, want the lock's error", err)
	}
}

func TestStartReportsACollectorItCannotSpawn(t *testing.T) {
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}}
	cfg := w.config(t.TempDir())
	cfg.Args = []string{"/nonexistent/agtk"}
	cfg.Spawn = nil
	_, err := Start(context.Background(), cfg)
	wantStartError(t, err, "spawn the collector")
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err = %v, want os.ErrNotExist", err)
	}
	if w.probes != 1 {
		t.Errorf("probed %d times, want 1: start waited for a collector it never spawned", w.probes)
	}
}

func TestStartSpawnsNothingWithoutALog(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(LogPath(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}}
	_, err := Start(context.Background(), w.config(dir))
	wantStartError(t, err, LogPath(dir))
	if len(w.spawned) != 0 {
		t.Errorf("spawned %d times", len(w.spawned))
	}
}

func TestStartCutsShortAProbeInFlightAtTheDeadline(t *testing.T) {
	dir := t.TempDir()
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}}
	cfg := w.config(dir)
	cfg.Wait = 30 * time.Millisecond
	blocked := 0
	cfg.Probe = func(ctx context.Context, _ int) sessionreg.Result {
		if len(w.spawned) == 0 {
			return sessionreg.Result{Kind: sessionreg.None}
		}
		blocked++
		select {
		case <-ctx.Done():
		case <-time.After(sessionreg.ProbeTimeout):
			t.Error("the probe outlived the wait")
		}
		return sessionreg.Result{Kind: sessionreg.Foreign}
	}
	began := time.Now()
	_, err := Start(context.Background(), cfg)
	wantStartError(t, err, "did not answer on port 47123", LogPath(dir))
	if took := time.Since(began); took >= sessionreg.ProbeTimeout {
		t.Errorf("Start took %v with a wait of %v", took, cfg.Wait)
	}
	if blocked != 1 {
		t.Errorf("probed %d times after the spawn, want 1: a probe started after the deadline", blocked)
	}
}

func TestStartEndsItsWaitWithTheContext(t *testing.T) {
	w := &fakeWorld{port: sessionreg.Result{Kind: sessionreg.None}, neverAnswer: true}
	cfg := w.config(t.TempDir())
	cfg.Wait, cfg.Poll = time.Minute, time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Start(ctx, cfg)
	wantStartError(t, err, "stopped waiting")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}
