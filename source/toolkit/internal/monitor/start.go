package monitor

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

const (
	// DefaultStartWait bounds how long Start waits for the spawned collector
	// to answer on its port.
	DefaultStartWait = 10 * time.Second

	defaultStartPoll = 100 * time.Millisecond
)

// StartConfig is what Start needs. The function fields are nil outside tests.
type StartConfig struct {
	// Dir is the usage state directory, which holds the pid file, the log and
	// the lock. It must exist.
	Dir string
	// Port is the collector's loopback port, usage.collector_port.
	Port int
	// Version is this binary's agtk version. A collector reporting any other
	// string is replaced; versions are compared as strings, never parsed.
	Version string
	// Probe asks the port who answers. Nil is Probe.
	Probe func(ctx context.Context, port int) Result
	// ResolveToken returns the key id and destination of the current ingest
	// token, or an error when none is usable. Nil asks usagetoken.Resolve.
	ResolveToken func() (keyID, destination string, err error)
	// Args is the collector's command line. Nil is this executable followed
	// by "monitor run".
	Args []string
	// Spawn starts cmd and lets it go. Nil starts it and releases the
	// process without waiting for it.
	Spawn func(cmd *exec.Cmd) error
	// Signal, Alive and CollectorRunning are StopConfig's.
	Signal           func(pid int, sig syscall.Signal) error
	Alive            func(pid int) bool
	CollectorRunning func(dir string) (bool, error)
	// StopWait and StopPoll are StopConfig's Wait and Poll.
	StopWait time.Duration
	StopPoll time.Duration
	// Wait bounds the wait for the spawned collector to answer. Zero is
	// DefaultStartWait.
	Wait time.Duration
	// Poll is the interval between probes of the spawned collector. Zero is
	// 100ms.
	Poll time.Duration
	// LockBound bounds the wait for the monitor lock. Zero is
	// DefaultLockBound.
	LockBound time.Duration
}

// StartError is a start that failed; the command exits 1. Err is set when an
// underlying error caused it, such as ErrBusy or a failed stop.
type StartError struct {
	Message string
	Err     error
}

func (e *StartError) Error() string {
	if e.Err != nil {
		return e.Message + ": " + e.Err.Error()
	}
	return e.Message
}

func (e *StartError) Unwrap() error { return e.Err }

// Start ensures a collector of this binary's version, sending with the
// current ingest token, serves cfg.Port, holding
// the monitor lock throughout so concurrent starts and stops never race on
// the port. A collector of another version, one whose reported token key id
// or destination differs from the current token's, or one the pid file records
// on another port is stopped, and its process has exited, before the
// replacement is spawned; one already draining is waited for: two collectors
// overlapping on one Store would forward the same rows twice. A matching
// listener counts as already running only when it is the collector cfg.Dir
// records; any other is refused, since a stop from cfg.Dir could not stop it.
// Nothing is spawned without an
// ingest token. Only the token's non-secret identifiers are compared; its
// secret is never read, printed or passed by this package: the collector
// inherits the environment and resolves the token itself.
func Start(ctx context.Context, cfg StartConfig) (Outcome, error) {
	probe, resolve, alive, running := cfg.Probe, cfg.ResolveToken, cfg.Alive, cfg.CollectorRunning
	if probe == nil {
		probe = Probe
	}
	if resolve == nil {
		resolve = func() (string, string, error) {
			tok, _, err := usagetoken.Resolve()
			return tok.KeyID(), tok.Destination(), err
		}
	}
	if alive == nil {
		alive = processAlive
	}
	if running == nil {
		running = CollectorRunning
	}
	lockBound := cfg.LockBound
	if lockBound <= 0 {
		lockBound = DefaultLockBound
	}

	release, err := Acquire(cfg.Dir, lockBound)
	if err != nil {
		return Outcome{}, &StartError{Message: "monitor: cannot start the collector", Err: err}
	}
	defer release()

	// The resolver's error names the token's environment variable, which
	// this command never names, so only the remedy is reported.
	keyID, destination, err := resolve()
	if err != nil {
		return Outcome{}, &StartError{Message: "monitor: no usable ingest token; run `agtk usage login`"}
	}

	stop := func() error {
		_, err := stopLocked(ctx, StopConfig{
			Dir:              cfg.Dir,
			Port:             cfg.Port,
			Probe:            probe,
			Signal:           cfg.Signal,
			Alive:            alive,
			CollectorRunning: running,
			Wait:             cfg.StopWait,
			Poll:             cfg.StopPoll,
		})
		return err
	}

	// Read before the probe: a pid recorded by then has bound its port, so a
	// quiet port means it is draining, not still coming up. With the collector
	// lock free the record is stale, whatever process now has its pid.
	pid, port, err := ReadPid(cfg.Dir)
	live := err == nil && alive(pid)
	if live {
		if live, err = running(cfg.Dir); err != nil {
			return Outcome{}, &StartError{Message: "monitor: cannot tell whether a collector is running", Err: err}
		}
	}
	elsewhere := live && port != 0 && port != cfg.Port

	res := probe(ctx, cfg.Port)
	if res.Kind == Foreign {
		return Outcome{}, &StartError{Message: fmt.Sprintf("monitor: port %d is held by a program that is not the collector; nothing signalled (set usage.collector_port to another port)", cfg.Port)}
	}
	matches := res.Kind == Daemon && res.Version == cfg.Version && res.KeyID == keyID && res.Destination == destination
	// Read after the probe: a collector records its pid before it serves, so
	// one that answered has its record in place.
	if matches {
		if !recorded(cfg.Dir, cfg.Port, res.PID, running) {
			return Outcome{}, &StartError{Message: fmt.Sprintf("monitor: port %d is served by pid %d, which is not the collector %s records; nothing signalled (stop it from its own state directory or set usage.collector_port to another port)", cfg.Port, res.PID, PidPath(cfg.Dir))}
		}
		return Outcome{Message: "already running"}, nil
	}
	if elsewhere || live && res.Kind == None {
		if err := stop(); err != nil {
			return Outcome{}, &StartError{Message: fmt.Sprintf("monitor: cannot replace the collector recorded in %s", PidPath(cfg.Dir)), Err: err}
		}
	}
	if res.Kind == Daemon {
		if err := stop(); err != nil {
			return Outcome{}, &StartError{Message: fmt.Sprintf("monitor: cannot replace the collector of version %q", res.Version), Err: err}
		}
	}

	if err := spawn(cfg); err != nil {
		return Outcome{}, err
	}
	return awaitStarted(ctx, cfg, probe, running)
}

// spawn starts the collector detached from this process: in its own session,
// reading /dev/null and writing the log. Env stays nil so the collector
// inherits this process's environment.
func spawn(cfg StartConfig) error {
	args := cfg.Args
	if args == nil {
		exe, err := os.Executable()
		if err != nil {
			return &StartError{Message: "monitor: locate this executable", Err: err}
		}
		args = []string{exe, "monitor", "run"}
	}
	launch := cfg.Spawn
	if launch == nil {
		launch = startDetached
	}

	logFile, err := PrepareLog(cfg.Dir)
	if err != nil {
		return &StartError{Message: "monitor: cannot start the collector", Err: err}
	}
	defer func() { _ = logFile.Close() }()
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		return &StartError{Message: "monitor: cannot start the collector", Err: err}
	}
	defer func() { _ = devNull.Close() }()

	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
	cmd := exec.Command(args[0], args[1:]...) // #nosec G204 -- args is this process's own os.Executable with a fixed argv unless a test names a command, and no shell is involved
	cmd.Stdin = devNull
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := launch(cmd); err != nil {
		return &StartError{Message: "monitor: spawn the collector", Err: err}
	}
	return nil
}

// startDetached starts cmd and releases it unwaited: the collector outlives
// this process, and the kernel reparents it once this process exits.
func startDetached(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// recorded reports whether the process that answered on port is the collector
// dir records: the pid file names its pid and port, and a collector holds dir's
// collector lock.
func recorded(dir string, port, answered int, running func(string) (bool, error)) bool {
	pid, recordedPort, err := ReadPid(dir)
	if err != nil || pid != answered || recordedPort != port {
		return false
	}
	held, err := running(dir)
	return err == nil && held
}

// awaitStarted probes until a collector of this binary's version answers and
// is the one this state directory records on cfg.Port. Any other listener that
// took the port first leaves the spawned collector unable to bind, so its
// answer is not a start. On timeout the spawned process is left alone: it may
// yet come up, and the log says why it has not.
func awaitStarted(ctx context.Context, cfg StartConfig, probe func(context.Context, int) Result, running func(string) (bool, error)) (Outcome, error) {
	wait, poll := cfg.Wait, cfg.Poll
	if wait <= 0 {
		wait = DefaultStartWait
	}
	if poll <= 0 {
		poll = defaultStartPoll
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		if res := probe(ctx, cfg.Port); res.Kind == Daemon && res.Version == cfg.Version && recorded(cfg.Dir, cfg.Port, res.PID, running) {
			return Outcome{Message: fmt.Sprintf("started (pid %d)", res.PID)}, nil
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			return Outcome{}, &StartError{Message: fmt.Sprintf("monitor: the collector did not answer on port %d within %s; see %s", cfg.Port, wait, LogPath(cfg.Dir))}
		case <-ctx.Done():
			return Outcome{}, &StartError{Message: "monitor: stopped waiting for the collector to answer", Err: ctx.Err()}
		}
	}
}
