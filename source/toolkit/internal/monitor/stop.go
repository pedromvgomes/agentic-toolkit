package monitor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
)

const (
	// DefaultStopWait bounds how long Stop waits for the daemon's process to
	// exit after SIGTERM.
	DefaultStopWait = 40 * time.Second
	// DefaultLockBound bounds how long Stop waits for the monitor lock.
	DefaultLockBound = 60 * time.Second

	defaultStopPoll = 100 * time.Millisecond

	// unwindSlack is how long a daemon may take to exit beyond its shutdown
	// bound.
	unwindSlack = 10 * time.Second
)

// StopConfig is what Stop needs. The function fields are nil outside tests.
type StopConfig struct {
	// Dir is the usage state directory, which holds the pid file and the
	// lock. It must exist.
	Dir string
	// Port is the collector's loopback port, probed when the pid file does
	// not record the port of a live process.
	Port int
	// Probe asks the port who answers. Nil is sessionreg.Probe.
	Probe func(ctx context.Context, port int) sessionreg.Result
	// Signal sends sig to pid. Nil signals through a process handle taken as
	// soon as the pid file is read.
	Signal func(pid int, sig syscall.Signal) error
	// Alive reports whether pid is still a running process. Nil asks the
	// kernel with signal 0.
	Alive func(pid int) bool
	// CollectorRunning reports whether a collector holds dir's collector lock.
	// Nil is CollectorRunning.
	CollectorRunning func(dir string) (bool, error)
	// Wait bounds the wait for the process to exit. Zero is DefaultStopWait. A
	// shutdown bound in the pid file raises it to outlast that bound.
	Wait time.Duration
	// Poll is the interval between liveness checks. Zero is 100ms.
	Poll time.Duration
	// LockBound bounds the wait for the monitor lock. Zero is
	// DefaultLockBound.
	LockBound time.Duration
}

// Outcome is what a successful stop reports.
type Outcome struct {
	Message string
}

// StopError is a stop that failed; the command exits 1. Err is set when an
// underlying error caused it, such as ErrBusy.
type StopError struct {
	Message string
	Err     error
}

func (e *StopError) Error() string {
	if e.Err != nil {
		return e.Message + ": " + e.Err.Error()
	}
	return e.Message
}

func (e *StopError) Unwrap() error { return e.Err }

// Stop stops the collector the pid file records, or finds none on cfg.Port,
// while holding the monitor lock.
func Stop(ctx context.Context, cfg StopConfig) (Outcome, error) {
	if cfg.LockBound <= 0 {
		cfg.LockBound = DefaultLockBound
	}
	release, err := Acquire(cfg.Dir, cfg.LockBound)
	if err != nil {
		return Outcome{}, &StopError{Message: "monitor: cannot stop the collector", Err: err}
	}
	defer release()
	return stopLocked(ctx, cfg)
}

// withDefaults returns cfg with every unset field but LockBound and Signal at
// its default. forRecord sets Signal.
func (cfg StopConfig) withDefaults() StopConfig {
	if cfg.Probe == nil {
		cfg.Probe = sessionreg.Probe
	}
	if cfg.Alive == nil {
		cfg.Alive = processAlive
	}
	if cfg.CollectorRunning == nil {
		cfg.CollectorRunning = CollectorRunning
	}
	if cfg.Wait <= 0 {
		cfg.Wait = DefaultStopWait
	}
	if cfg.Poll <= 0 {
		cfg.Poll = defaultStopPoll
	}
	return cfg
}

// forRecord returns cfg fitted to the recorded collector: Wait outlasts the
// shutdown bound it was started with, which usage.request_timeout may have
// left behind since, and an unset Signal goes through a handle on pid. The
// returned function releases the handle.
func (cfg StopConfig) forRecord(pid int, bound time.Duration) (StopConfig, func()) {
	if bound > 0 {
		cfg.Wait = max(cfg.Wait, bound+unwindSlack)
	}
	if cfg.Signal != nil {
		return cfg, func() {}
	}
	proc, _ := os.FindProcess(pid) // never fails on Unix; a process already gone fails at the signal
	cfg.Signal = func(_ int, sig syscall.Signal) error { return proc.Signal(sig) }
	return cfg, func() { _ = proc.Release() }
}

// stopLocked is Stop for a caller already holding the monitor lock.
//
// The order keeps SIGTERM from a process that was given a recycled pid: read
// the record, take a handle on its pid, probe, check the collector lock, read
// the record again, signal. On Linux the handle is a pidfd, so a process given
// the pid after it was taken is never signalled. macOS has no process handle:
// the pid can still be recycled there between the last check and the signal.
//
// The pid file's record counts as live only while its pid is alive and the
// collector lock is held: with the lock free the kernel may have given the pid
// to an unrelated process. Only a process both the identity answer and the pid
// file name is signalled, and only while the lock is held: the answer is
// whatever the listener chooses to report, and it may come from a daemon this
// state directory does not own. Success waits for the process to exit, not
// for the port to go quiet: the daemon closes its listener at once on SIGTERM
// while the forwards in flight still run. For the same reason a quiet port with
// a live recorded pid is a collector still draining: it is waited for, never
// signalled, and its pid file stays until it has exited.
//
// The port probed is the one a live recorded process serves, which differs from
// cfg.Port once usage.collector_port has changed under a running collector.
func stopLocked(ctx context.Context, cfg StopConfig) (Outcome, error) {
	cfg = cfg.withDefaults()

	pid, port, bound, readErr := readRecord(cfg.Dir)
	if readErr == nil {
		var release func()
		cfg, release = cfg.forRecord(pid, bound)
		defer release()
	}
	live := readErr == nil && cfg.Alive(pid)
	if live {
		var err error
		if live, err = cfg.CollectorRunning(cfg.Dir); err != nil {
			return Outcome{}, &StopError{Message: "monitor: cannot tell whether a collector is running", Err: err}
		}
	}
	if !live || port == 0 {
		port = cfg.Port
	}

	res := cfg.Probe(ctx, port)
	switch res.Kind {
	case sessionreg.None:
		if !live {
			return discardStaleRecord(cfg.Dir)
		}
		return awaitDrained(ctx, cfg, pid, port)
	case sessionreg.Foreign:
		return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: port %d is held by a program that is not the collector; nothing signalled", port)}
	}

	switch {
	case os.IsNotExist(readErr):
		return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: the collector on port %d reports pid %d but %s does not exist; nothing signalled", port, res.PID, PidPath(cfg.Dir))}
	case readErr != nil:
		return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: the collector on port %d reports pid %d but %s cannot be read; nothing signalled", port, res.PID, PidPath(cfg.Dir)), Err: readErr}
	case pid != res.PID:
		return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: the collector on port %d reports pid %d but %s holds pid %d; nothing signalled", port, res.PID, PidPath(cfg.Dir), pid)}
	}
	return terminate(ctx, cfg, pid, port)
}

// discardStaleRecord ends a stop that found no collector.
func discardStaleRecord(dir string) (Outcome, error) {
	err := RemoveStalePid(dir)
	if errors.Is(err, ErrBusy) {
		return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: a collector is starting or still exiting in %s; nothing signalled, run the stop again", dir)}
	}
	if err != nil {
		return Outcome{}, &StopError{Message: "monitor: remove stale pid file", Err: err}
	}
	return Outcome{Message: "not running"}, nil
}

// awaitDrained waits, without signalling, for the recorded collector whose
// port is already quiet, and removes its pid file once it has exited.
func awaitDrained(ctx context.Context, cfg StopConfig, pid, port int) (Outcome, error) {
	if err := awaitExit(ctx, cfg, pid); err != nil {
		return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: nothing answers on port %d and nothing was signalled", port), Err: err}
	}
	if err := RemovePid(cfg.Dir, pid); err != nil {
		return Outcome{}, &StopError{Message: "monitor: remove stale pid file", Err: err}
	}
	return Outcome{Message: fmt.Sprintf("stopped (pid %d)", pid)}, nil
}

// terminate signals pid, which both the pid file and the listener on port name,
// only while the collector lock is held and the pid file still names it, and
// waits for it to exit.
func terminate(ctx context.Context, cfg StopConfig, pid, port int) (Outcome, error) {
	held, err := cfg.CollectorRunning(cfg.Dir)
	if err != nil {
		return Outcome{}, &StopError{Message: "monitor: cannot tell whether a collector is running; nothing signalled", Err: err}
	}
	if !held {
		return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: the collector on port %d reports pid %d but no collector holds %s; nothing signalled", port, pid, CollectorLockPath(cfg.Dir))}
	}
	if recorded, _, err := ReadPid(cfg.Dir); err != nil || recorded != pid {
		return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: the record in %s changed while stopping pid %d; nothing signalled, run the stop again", PidPath(cfg.Dir), pid), Err: err}
	}
	if err := cfg.Signal(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) || errors.Is(err, os.ErrProcessDone) {
			return Outcome{Message: fmt.Sprintf("stopped (pid %d)", pid)}, nil
		}
		return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: signal the collector (pid %d)", pid), Err: err}
	}
	if err := awaitExit(ctx, cfg, pid); err != nil {
		return Outcome{}, err
	}
	return Outcome{Message: fmt.Sprintf("stopped (pid %d)", pid)}, nil
}

// awaitExit waits at most cfg.Wait for pid to exit and leaves it running when
// it does not.
func awaitExit(ctx context.Context, cfg StopConfig, pid int) error {
	deadline := time.NewTimer(cfg.Wait)
	defer deadline.Stop()
	tick := time.NewTicker(cfg.Poll)
	defer tick.Stop()
	for cfg.Alive(pid) {
		select {
		case <-tick.C:
		case <-deadline.C:
			return &StopError{Message: fmt.Sprintf("monitor: the collector (pid %d in %s) did not exit within %s; it is left running", pid, PidPath(cfg.Dir), cfg.Wait)}
		case <-ctx.Done():
			return &StopError{Message: fmt.Sprintf("monitor: stopped waiting for the collector (pid %d) to exit", pid), Err: ctx.Err()}
		}
	}
	return nil
}

// processAlive reports whether pid is a running process. EPERM means it exists
// under another user. A zombie is exited: signal 0 succeeds on one, and a
// collector reparented to a PID 1 that does not reap would otherwise never
// read as gone. Where /proc is unreadable only signal 0 is asked.
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	if err != nil {
		return errors.Is(err, syscall.EPERM)
	}
	if stat, rerr := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); rerr == nil && statIsZombie(string(stat)) {
		return false
	}
	return true
}

// statIsZombie reports whether the /proc/<pid>/stat text has state Z. The comm
// field is parenthesised and may hold spaces and parentheses, so the state is
// the first field after the last ')'.
func statIsZombie(stat string) bool {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return false
	}
	f := strings.Fields(stat[i+1:])
	return len(f) > 0 && f[0] == "Z"
}

// StopWaitFor is how long to wait for a daemon to exit after SIGTERM when its
// requests take up to requestTimeout: the daemon's shutdown bound plus slack
// for it to unwind. It equals DefaultStopWait for a zero requestTimeout.
func StopWaitFor(requestTimeout time.Duration) time.Duration {
	return ShutdownTimeoutFor(requestTimeout) + unwindSlack
}

// LockBoundFor is how long a waiter holds out for the monitor lock when the
// daemon's requests take up to requestTimeout. The longest hold is a replacing
// Start, which waits out the old daemon's stop and then the new one's start, so
// a waiter has to outlast both or it gives up with ErrBusy while the holder is
// still working. It is never below DefaultLockBound. A holder stopping a daemon
// that recorded a longer shutdown bound than requestTimeout gives can outlast
// it; the waiter then fails with ErrBusy and changes nothing.
func LockBoundFor(requestTimeout time.Duration) time.Duration {
	return max(DefaultLockBound, StopWaitFor(requestTimeout)+DefaultStartWait+10*time.Second)
}
