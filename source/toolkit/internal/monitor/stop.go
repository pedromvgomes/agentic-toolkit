package monitor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

const (
	// DefaultStopWait bounds how long Stop waits for the daemon's process to
	// exit after SIGTERM.
	DefaultStopWait = 30 * time.Second
	// DefaultLockBound bounds how long Stop waits for the monitor lock.
	DefaultLockBound = 60 * time.Second

	defaultStopPoll = 100 * time.Millisecond
)

// StopConfig is what Stop needs. The function fields are nil outside tests.
type StopConfig struct {
	// Dir is the usage state directory, which holds the pid file and the
	// lock. It must exist.
	Dir string
	// Port is the collector's loopback port.
	Port int
	// Probe asks the port who answers. Nil is Probe.
	Probe func(ctx context.Context, port int) Result
	// Signal sends sig to pid. Nil is syscall.Kill.
	Signal func(pid int, sig syscall.Signal) error
	// Alive reports whether pid is still a running process. Nil asks the
	// kernel with signal 0.
	Alive func(pid int) bool
	// Wait bounds the wait for the process to exit. Zero is DefaultStopWait.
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

// Stop stops the collector on cfg.Port while holding the monitor lock.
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

// stopLocked is Stop for a caller already holding the monitor lock.
//
// Only a process both the identity answer and the pid file name is
// signalled: the pid file alone may name a pid the kernel has since given to
// an unrelated process, and the answer alone may come from a daemon this
// state directory does not own. Success waits for the process to exit, not
// for the port to go quiet: the daemon closes its listener at once on SIGTERM
// while the forwards in flight still run.
func stopLocked(ctx context.Context, cfg StopConfig) (Outcome, error) {
	probe, signal, alive := cfg.Probe, cfg.Signal, cfg.Alive
	if probe == nil {
		probe = Probe
	}
	if signal == nil {
		signal = syscall.Kill
	}
	if alive == nil {
		alive = processAlive
	}
	wait, poll := cfg.Wait, cfg.Poll
	if wait <= 0 {
		wait = DefaultStopWait
	}
	if poll <= 0 {
		poll = defaultStopPoll
	}

	res := probe(ctx, cfg.Port)
	switch res.Kind {
	case None:
		if err := RemoveStalePid(cfg.Dir); err != nil {
			return Outcome{}, &StopError{Message: "monitor: remove stale pid file", Err: err}
		}
		return Outcome{Message: "not running"}, nil
	case Foreign:
		return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: port %d is held by a program that is not the collector; nothing signalled", cfg.Port)}
	}

	pid, err := ReadPid(cfg.Dir)
	switch {
	case os.IsNotExist(err):
		return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: the collector on port %d reports pid %d but %s does not exist; nothing signalled", cfg.Port, res.PID, PidPath(cfg.Dir))}
	case err != nil:
		return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: the collector on port %d reports pid %d but %s cannot be read; nothing signalled", cfg.Port, res.PID, PidPath(cfg.Dir)), Err: err}
	case pid != res.PID:
		return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: the collector on port %d reports pid %d but %s holds pid %d; nothing signalled", cfg.Port, res.PID, PidPath(cfg.Dir), pid)}
	}

	if err := signal(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return Outcome{Message: fmt.Sprintf("stopped (pid %d)", pid)}, nil
		}
		return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: signal the collector (pid %d)", pid), Err: err}
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for alive(pid) {
		select {
		case <-tick.C:
		case <-deadline.C:
			return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: the collector (pid %d) did not exit within %s; it is left running", pid, wait)}
		case <-ctx.Done():
			return Outcome{}, &StopError{Message: fmt.Sprintf("monitor: stopped waiting for the collector (pid %d) to exit", pid), Err: ctx.Err()}
		}
	}
	return Outcome{Message: fmt.Sprintf("stopped (pid %d)", pid)}, nil
}

// processAlive reports whether pid exists. EPERM means it exists under
// another user.
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// StopWaitFor is how long to wait for a daemon to exit after SIGTERM when its
// requests take up to requestTimeout: the daemon's shutdown bound plus slack
// for it to unwind. It equals DefaultStopWait for a zero requestTimeout.
func StopWaitFor(requestTimeout time.Duration) time.Duration {
	return ShutdownTimeoutFor(requestTimeout) + 10*time.Second
}

// LockBoundFor is how long a waiter holds out for the monitor lock when the
// daemon's requests take up to requestTimeout. The longest hold is a replacing
// Start, which waits out the old daemon's stop and then the new one's start, so
// a waiter has to outlast both or it gives up with ErrBusy while the holder is
// still working. It is never below DefaultLockBound.
func LockBoundFor(requestTimeout time.Duration) time.Duration {
	return max(DefaultLockBound, StopWaitFor(requestTimeout)+DefaultStartWait+10*time.Second)
}
