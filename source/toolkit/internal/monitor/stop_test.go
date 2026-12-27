package monitor

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
)

// fakeProcs records every signal and answers liveness from a countdown, so no
// test signals a real process it did not start.
type fakeProcs struct {
	mu         sync.Mutex
	signalled  []int
	aliveFor   int // liveness checks that answer true before the process is gone
	aliveCalls int
	probes     []sessionreg.Result
	probeCalls int
	lockFree   bool // no collector holds the collector lock
}

func (f *fakeProcs) probe(context.Context, int) sessionreg.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := min(f.probeCalls, len(f.probes)-1)
	f.probeCalls++
	return f.probes[i]
}

func (f *fakeProcs) signal(pid int, sig syscall.Signal) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if sig != syscall.SIGTERM {
		panic("unexpected signal " + sig.String())
	}
	f.signalled = append(f.signalled, pid)
	return nil
}

func (f *fakeProcs) alive(int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.aliveCalls++
	return f.aliveCalls <= f.aliveFor
}

func (f *fakeProcs) running(string) (bool, error) { return !f.lockFree, nil }

func (f *fakeProcs) config(dir string) StopConfig {
	return StopConfig{
		Dir:              dir,
		Port:             47123,
		Probe:            f.probe,
		Signal:           f.signal,
		Alive:            f.alive,
		CollectorRunning: f.running,
		Wait:             time.Second,
		Poll:             time.Millisecond,
		LockBound:        time.Second,
	}
}

func wantStopError(t *testing.T, err error, parts ...string) {
	t.Helper()
	var se *StopError
	if !errors.As(err, &se) {
		t.Fatalf("err = %v, want a *StopError", err)
	}
	for _, p := range parts {
		if !strings.Contains(err.Error(), p) {
			t.Errorf("error %q does not name %q", err, p)
		}
	}
}

func TestStopSucceedsWhenNothingRuns(t *testing.T) {
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.None}}}
	out, err := Stop(context.Background(), f.config(t.TempDir()))
	if err != nil || out.Message != "not running" {
		t.Fatalf("Stop = %+v, %v", out, err)
	}
	if len(f.signalled) != 0 {
		t.Errorf("signalled %v", f.signalled)
	}
}

func TestStopRemovesAStalePidFileWithoutSignallingIt(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 4242, 47123, 0); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.None}}}
	out, err := Stop(context.Background(), f.config(dir))
	if err != nil || out.Message != "not running" {
		t.Fatalf("Stop = %+v, %v", out, err)
	}
	if len(f.signalled) != 0 {
		t.Errorf("signalled %v", f.signalled)
	}
	if _, err := os.Stat(PidPath(dir)); !os.IsNotExist(err) {
		t.Errorf("stale pid file remains: %v", err)
	}
}

func TestStopKeepsTheRecordOfACollectorThatStartsAfterTheProbe(t *testing.T) {
	dir := t.TempDir()
	release, err := acquireLock(CollectorLockPath(dir), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := WritePid(dir, 4242, 47123, 0); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.None}}, aliveFor: 1 << 30, lockFree: true}
	_, err = Stop(context.Background(), f.config(dir))
	wantStopError(t, err, "starting or still exiting", dir, "again")
	if len(f.signalled) != 0 {
		t.Errorf("signalled %v", f.signalled)
	}
	if pid, port, err := ReadPid(dir); err != nil || pid != 4242 || port != 47123 {
		t.Errorf("pid file = %d, %d, %v, want the live collector's record", pid, port, err)
	}
}

func TestStopRefusesAForeignListener(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 4242, 47123, 0); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.Foreign}}}
	_, err := Stop(context.Background(), f.config(dir))
	wantStopError(t, err, "47123")
	if len(f.signalled) != 0 {
		t.Errorf("signalled %v", f.signalled)
	}
}

func TestStopRefusesADaemonWithoutAPidFile(t *testing.T) {
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.Daemon, PID: 4242}}}
	_, err := Stop(context.Background(), f.config(t.TempDir()))
	wantStopError(t, err, "4242", pidFileName)
	if len(f.signalled) != 0 {
		t.Errorf("signalled %v", f.signalled)
	}
}

func TestStopRefusesADaemonWhosePidFileDisagrees(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 5151, 47123, 0); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.Daemon, PID: 4242}}}
	_, err := Stop(context.Background(), f.config(dir))
	wantStopError(t, err, "4242", "5151")
	if len(f.signalled) != 0 {
		t.Errorf("signalled %v", f.signalled)
	}
}

func TestStopDiscardsARecordWhosePidBelongsToAnUnrelatedProcess(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 4242, 47123, 0); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.None}}, aliveFor: 1 << 30}
	cfg := f.config(dir)
	cfg.CollectorRunning = nil // the real lock, which nothing holds
	out, err := Stop(context.Background(), cfg)
	if err != nil || out.Message != "not running" {
		t.Fatalf("Stop = %+v, %v", out, err)
	}
	if f.aliveCalls != 1 {
		t.Errorf("liveness checked %d times, want 1: stop waited for an unrelated process", f.aliveCalls)
	}
	if len(f.signalled) != 0 {
		t.Errorf("signalled %v", f.signalled)
	}
	if _, err := os.Stat(PidPath(dir)); !os.IsNotExist(err) {
		t.Errorf("stale pid file remains: %v", err)
	}
}

func TestStopNeverSignalsAnAgreedPidWhileTheCollectorLockIsFree(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 4242, 47123, 0); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.Daemon, PID: 4242}}, aliveFor: 1 << 30, lockFree: true}
	_, err := Stop(context.Background(), f.config(dir))
	wantStopError(t, err, "4242", CollectorLockPath(dir), "nothing signalled")
	if len(f.signalled) != 0 {
		t.Errorf("signalled %v", f.signalled)
	}
}

func TestStopSignalsTheAgreedPidOnceAndSucceedsOnlyOnceItExits(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 4242, 47123, 0); err != nil {
		t.Fatal(err)
	}
	// The port goes quiet straight after the signal while the process keeps
	// running for three more checks. The first check precedes the probe.
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.Daemon, PID: 4242}, {Kind: sessionreg.None}}, aliveFor: 4}
	out, err := Stop(context.Background(), f.config(dir))
	if err != nil || !strings.Contains(out.Message, "4242") {
		t.Fatalf("Stop = %+v, %v", out, err)
	}
	if len(f.signalled) != 1 || f.signalled[0] != 4242 {
		t.Errorf("signalled %v, want [4242]", f.signalled)
	}
	if f.probeCalls != 1 {
		t.Errorf("probed %d times, want 1: a quiet port is not a stopped process", f.probeCalls)
	}
	if f.aliveCalls != 5 {
		t.Errorf("liveness checked %d times, want 5: success came before the process exited", f.aliveCalls)
	}
}

func TestStopFindsTheCollectorOnItsRecordedPort(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 4242, 40001, 0); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{aliveFor: 2}
	cfg := f.config(dir)
	cfg.Probe = func(_ context.Context, port int) sessionreg.Result {
		if port == 40001 {
			return sessionreg.Result{Kind: sessionreg.Daemon, PID: 4242}
		}
		return sessionreg.Result{Kind: sessionreg.None}
	}
	out, err := Stop(context.Background(), cfg)
	if err != nil || out.Message != "stopped (pid 4242)" {
		t.Fatalf("Stop = %+v, %v", out, err)
	}
	if len(f.signalled) != 1 || f.signalled[0] != 4242 {
		t.Errorf("signalled %v, want [4242]", f.signalled)
	}
}

func TestStopWaitsForADrainingCollectorWithoutSignallingIt(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 4242, 47123, 0); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.None}}, aliveFor: 4}
	cfg := f.config(dir)
	cfg.Alive = func(pid int) bool {
		if _, err := os.Stat(PidPath(dir)); err != nil {
			t.Errorf("the pid file was gone before the process: %v", err)
		}
		return f.alive(pid)
	}
	out, err := Stop(context.Background(), cfg)
	if err != nil || out.Message != "stopped (pid 4242)" {
		t.Fatalf("Stop = %+v, %v", out, err)
	}
	if f.aliveCalls != 5 {
		t.Errorf("liveness checked %d times, want 5: success came before the process exited", f.aliveCalls)
	}
	if len(f.signalled) != 0 {
		t.Errorf("signalled %v", f.signalled)
	}
	if _, err := os.Stat(PidPath(dir)); !os.IsNotExist(err) {
		t.Errorf("pid file remains after the process exited: %v", err)
	}
}

func TestStopKeepsThePidFileOfADrainingCollectorThatOutlivesTheWait(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 4242, 47123, 0); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.None}}, aliveFor: 1 << 30}
	cfg := f.config(dir)
	cfg.Wait = 30 * time.Millisecond
	_, err := Stop(context.Background(), cfg)
	wantStopError(t, err, "4242", PidPath(dir), "did not exit", "left running")
	if len(f.signalled) != 0 {
		t.Errorf("signalled %v", f.signalled)
	}
	if pid, _, err := ReadPid(dir); err != nil || pid != 4242 {
		t.Errorf("pid file = %d, %v", pid, err)
	}
}

func TestStopLeavesADaemonThatOutlivesTheWaitRunning(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 4242, 47123, 0); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.Daemon, PID: 4242}}, aliveFor: 1 << 30}
	cfg := f.config(dir)
	cfg.Wait = 30 * time.Millisecond
	_, err := Stop(context.Background(), cfg)
	wantStopError(t, err, "4242", "left running")
	if len(f.signalled) != 1 || f.signalled[0] != 4242 {
		t.Errorf("signalled %v, want one SIGTERM to 4242", f.signalled)
	}
}

func TestStopOutwaitsTheRecordedShutdownBound(t *testing.T) {
	for name, c := range map[string]struct {
		answer    sessionreg.Result
		signalled int
	}{
		"signalled": {sessionreg.Result{Kind: sessionreg.Daemon, PID: 4242}, 1},
		"draining":  {sessionreg.Result{Kind: sessionreg.None}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := WritePid(dir, 4242, 47123, time.Second); err != nil {
				t.Fatal(err)
			}
			f := &fakeProcs{probes: []sessionreg.Result{c.answer}}
			cfg := f.config(dir)
			cfg.Wait = 30 * time.Millisecond
			exit := time.Now().Add(150 * time.Millisecond)
			cfg.Alive = func(int) bool { return time.Now().Before(exit) }
			out, err := Stop(context.Background(), cfg)
			if err != nil || out.Message != "stopped (pid 4242)" {
				t.Fatalf("Stop = %+v, %v", out, err)
			}
			if len(f.signalled) != c.signalled {
				t.Errorf("signalled %v, want %d signals", f.signalled, c.signalled)
			}
		})
	}
}

func TestStopWaitsAsConfiguredForARecordWithoutAShutdownBound(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(PidPath(dir), []byte("4242 47123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.Daemon, PID: 4242}}, aliveFor: 1 << 30}
	cfg := f.config(dir)
	cfg.Wait = 30 * time.Millisecond
	_, err := Stop(context.Background(), cfg)
	wantStopError(t, err, "did not exit within 30ms")
}

func TestTheRecordedShutdownBoundOnlyRaisesTheWait(t *testing.T) {
	for _, c := range []struct{ wait, bound, want time.Duration }{
		{30 * time.Second, 0, 30 * time.Second},
		{time.Second, 0, time.Second},
		{30 * time.Second, 125 * time.Second, 135 * time.Second},
		{135 * time.Second, 20 * time.Second, 135 * time.Second},
	} {
		cfg, release := StopConfig{Wait: c.wait}.forRecord(os.Getpid(), c.bound)
		release()
		if cfg.Wait != c.want {
			t.Errorf("wait %v, bound %v: got %v, want %v", c.wait, c.bound, cfg.Wait, c.want)
		}
	}
}

func TestStopSignalsNothingWhenTheRecordChangesBeforeTheSignal(t *testing.T) {
	for name, change := range map[string]func(dir string) error{
		"another pid": func(dir string) error { return WritePid(dir, 5151, 47123, 0) },
		"removed":     func(dir string) error { return os.Remove(PidPath(dir)) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := WritePid(dir, 4242, 47123, 0); err != nil {
				t.Fatal(err)
			}
			f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.Daemon, PID: 4242}}, aliveFor: 1}
			cfg := f.config(dir)
			calls := 0
			cfg.CollectorRunning = func(string) (bool, error) {
				if calls++; calls == 2 {
					if err := change(dir); err != nil {
						t.Error(err)
					}
				}
				return true, nil
			}
			_, err := Stop(context.Background(), cfg)
			wantStopError(t, err, PidPath(dir), "changed while stopping", "4242", "nothing signalled", "again")
			if len(f.signalled) != 0 {
				t.Errorf("signalled %v", f.signalled)
			}
		})
	}
}

func TestStopDiscardsAFIFOAtThePidPath(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(PidPath(dir), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.None}}}
	within(t, "Stop", func() {
		if out, err := Stop(context.Background(), f.config(dir)); err != nil || out.Message != "not running" {
			t.Errorf("Stop = %+v, %v", out, err)
		}
	})
	if _, err := os.Lstat(PidPath(dir)); !os.IsNotExist(err) {
		t.Errorf("the FIFO remains: %v", err)
	}
}

func TestStopGivesUpWhenTheLockStaysHeld(t *testing.T) {
	dir := t.TempDir()
	release, err := Acquire(dir, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.None}}}
	cfg := f.config(dir)
	cfg.LockBound = 30 * time.Millisecond
	_, err = Stop(context.Background(), cfg)
	wantStopError(t, err)
	if !errors.Is(err, ErrBusy) {
		t.Errorf("err = %v, want ErrBusy", err)
	}
	if f.probeCalls != 0 {
		t.Errorf("probed %d times without the lock", f.probeCalls)
	}
}

func TestStopTerminatesARealProcessAndReturnsAfterItExits(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Skipf("sleep unavailable: %v", err)
	}
	reaped := make(chan struct{})
	go func() { _ = cmd.Wait(); close(reaped) }()
	// Process.Kill refuses once Wait has reaped the child, so it can never
	// reach a reused pid.
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-reaped })

	pid := cmd.Process.Pid
	dir := t.TempDir()
	if err := WritePid(dir, pid, 47123, 0); err != nil {
		t.Fatal(err)
	}
	release, err := acquireLock(CollectorLockPath(dir), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cfg := StopConfig{
		Dir:  dir,
		Port: 47123,
		Probe: func(context.Context, int) sessionreg.Result {
			return sessionreg.Result{Kind: sessionreg.Daemon, PID: pid}
		},
		Wait: 10 * time.Second,
		Poll: 5 * time.Millisecond,
	}
	out, err := Stop(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Stop = %+v, %v", out, err)
	}
	// The kernel forgets the pid only once Wait has reaped it, so Stop
	// returning means the process is gone; Wait's own bookkeeping may still
	// be finishing.
	select {
	case <-reaped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop returned while the process was still running")
	}
	if ws := cmd.ProcessState.Sys().(syscall.WaitStatus); ws.Signal() != syscall.SIGTERM {
		t.Errorf("process ended with %v, want SIGTERM", cmd.ProcessState)
	}
}

func TestShutdownAndStopBoundsCoverTheWorstCase(t *testing.T) {
	if got := ShutdownTimeoutFor(0); got != DefaultShutdownTimeout {
		t.Errorf("zero request timeout: shutdown %v, want %v", got, DefaultShutdownTimeout)
	}
	if got := StopWaitFor(0); got != DefaultStopWait {
		t.Errorf("zero request timeout: stop wait %v, want %v", got, DefaultStopWait)
	}
	rt := 60 * time.Second
	if got := ShutdownTimeoutFor(rt); got <= 4*rt {
		t.Errorf("shutdown bound %v does not cover a handler's read and send, a settlement under way and the last send %v", got, 4*rt)
	}
	if got := StopWaitFor(rt); got <= ShutdownTimeoutFor(rt) {
		t.Errorf("stop wait %v does not outlast the shutdown bound %v", got, ShutdownTimeoutFor(rt))
	}
	if got := LockBoundFor(0); got != DefaultLockBound {
		t.Errorf("zero request timeout: lock bound %v, want %v", got, DefaultLockBound)
	}
	if got := LockBoundFor(rt); got <= StopWaitFor(rt)+DefaultStartWait {
		t.Errorf("lock bound %v does not outlast a replacing Start's hold %v", got, StopWaitFor(rt)+DefaultStartWait)
	}
}

func TestStatIsZombie(t *testing.T) {
	for _, c := range []struct {
		name, stat string
		want       bool
	}{
		{"zombie", "123 (agtk) Z 1 123 123 0 -1", true},
		{"sleeping", "123 (agtk) S 1 123 123 0 -1", false},
		{"comm with spaces and parens", "123 (a) Z (b) S 1 2) Z 1 123", true},
		{"comm mimicking a zombie", "123 (x) Z) S 1 123", false},
		{"comm closing at the first byte", ") Z", true},
		{"no comm", "garbage", false},
		{"nothing after comm", "123 (agtk)", false},
	} {
		if got := statIsZombie(c.stat); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestStopWithNoLockBoundWaitsForTheLock(t *testing.T) {
	dir := t.TempDir()
	release, err := Acquire(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	calls := releaseOnSleep(t, 1, release)
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.None}}}
	cfg := f.config(dir)
	cfg.LockBound = 0
	cfg.Probe = func(ctx context.Context, port int) sessionreg.Result {
		if *calls == 0 {
			t.Error("probed while another command held the lock")
		}
		return f.probe(ctx, port)
	}
	if out, err := Stop(context.Background(), cfg); err != nil || out.Message != "not running" {
		t.Fatalf("Stop = %+v, %v, want it to outwait the lock's holder", out, err)
	}
	if *calls != 1 || f.probeCalls == 0 {
		t.Errorf("waited %d times for the lock and probed %d times, want 1 and at least 1", *calls, f.probeCalls)
	}
}

func TestStopWithNoWaitOrPollWaitsForTheProcessToExit(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 4242, 47123, 0); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.Daemon, PID: 4242}}, aliveFor: 2}
	cfg := f.config(dir)
	cfg.Wait, cfg.Poll = 0, 0
	if out, err := Stop(context.Background(), cfg); err != nil || out.Message != "stopped (pid 4242)" {
		t.Fatalf("Stop = %+v, %v", out, err)
	}
}

func TestStopEndsItsWaitWithTheContext(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 4242, 47123, 0); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.Daemon, PID: 4242}}, aliveFor: 1 << 30}
	cfg := f.config(dir)
	cfg.Wait, cfg.Poll = time.Minute, time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Stop(ctx, cfg)
	wantStopError(t, err, "4242", "stopped waiting")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestStopSignalsNothingWhenTheCollectorLockCannotBeRead(t *testing.T) {
	unreadable := errors.New("lock unreadable")
	for name, failing := range map[string]int{"before the probe": 1, "before the signal": 2} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := WritePid(dir, 4242, 47123, 0); err != nil {
				t.Fatal(err)
			}
			f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.Daemon, PID: 4242}}, aliveFor: 1}
			cfg := f.config(dir)
			calls := 0
			cfg.CollectorRunning = func(string) (bool, error) {
				if calls++; calls == failing {
					return true, unreadable
				}
				return true, nil
			}
			_, err := Stop(context.Background(), cfg)
			wantStopError(t, err, "cannot tell whether a collector is running")
			if !errors.Is(err, unreadable) {
				t.Errorf("err = %v, want the lock's error", err)
			}
			if f.probeCalls != failing-1 || len(f.signalled) != 0 {
				t.Errorf("probed %d times, signalled %v", f.probeCalls, f.signalled)
			}
		})
	}
}

func TestStopReportsAStalePidFileItCannotRemove(t *testing.T) {
	dir := t.TempDir()
	blockPidPath(t, dir)
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.None}}}
	_, err := Stop(context.Background(), f.config(dir))
	wantStopError(t, err, "remove stale pid file", PidPath(dir))
}

func TestStopRefusesADaemonWhosePidFileCannotBeRead(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(PidPath(dir), []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.Daemon, PID: 4242}}}
	_, err := Stop(context.Background(), f.config(dir))
	wantStopError(t, err, "4242", "cannot be read", "nothing signalled")
	if len(f.signalled) != 0 {
		t.Errorf("signalled %v", f.signalled)
	}
}

func TestStopTreatsAProcessGoneAtTheSignalAsStopped(t *testing.T) {
	for name, c := range map[string]struct {
		signalErr error
		stopped   bool
	}{
		"gone":                 {syscall.ESRCH, true},
		"gone from its handle": {os.ErrProcessDone, true},
		"not permitted":        {syscall.EPERM, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := WritePid(dir, 4242, 47123, 0); err != nil {
				t.Fatal(err)
			}
			f := &fakeProcs{probes: []sessionreg.Result{{Kind: sessionreg.Daemon, PID: 4242}}, aliveFor: 1}
			cfg := f.config(dir)
			cfg.Signal = func(int, syscall.Signal) error { return c.signalErr }
			out, err := Stop(context.Background(), cfg)
			if c.stopped {
				if err != nil || out.Message != "stopped (pid 4242)" {
					t.Fatalf("Stop = %+v, %v", out, err)
				}
				return
			}
			wantStopError(t, err, "4242")
			if !errors.Is(err, c.signalErr) {
				t.Errorf("err = %v, want %v", err, c.signalErr)
			}
		})
	}
}

func TestProcessAliveReportsThisProcess(t *testing.T) {
	if !processAlive(os.Getpid()) {
		t.Error("this process reads as exited")
	}
}

func TestProcessAliveReportsAnUnreapedChildAsExited(t *testing.T) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc: a zombie cannot be told from a running process")
	}
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Skipf("true unavailable: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Wait() })
	waitFor(t, "the unreaped child to read as exited", func() bool { return !processAlive(cmd.Process.Pid) })
}
