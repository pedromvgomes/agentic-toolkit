// Package monitor holds what the collector's start and stop commands share:
// the files they keep in the usage state directory and the probe that tells
// the collector from another program on its port.
package monitor

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

const (
	pidFileName = "collector.pid"
	logFileName = "collector.log"
	lockName    = "monitor.lock"

	collectorLockName = "collector.lock"

	fileMode os.FileMode = 0o600

	// maxLogSize is the size above which PrepareLog truncates the log.
	maxLogSize = 1 << 20

	lockPoll = 20 * time.Millisecond

	// collectorLockBound outlasts the instant CollectorRunning or
	// RemoveStalePid holds the lock.
	collectorLockBound = time.Second
)

// sleep is a test seam for the wait between attempts at a held lock.
var sleep = time.Sleep

// ErrBusy is returned by Acquire when another monitor command holds the lock
// for longer than the bound. Test for it with errors.Is.
var ErrBusy = errors.New("monitor: another monitor command is running")

// PidPath is the collector's pid file in dir.
func PidPath(dir string) string { return filepath.Join(dir, pidFileName) }

// LogPath is the collector's log file in dir.
func LogPath(dir string) string { return filepath.Join(dir, logFileName) }

// LockPath is the lock serialising start and stop in dir.
func LockPath(dir string) string { return filepath.Join(dir, lockName) }

// CollectorLockPath is the lock a collector holds in dir for its whole life.
func CollectorLockPath(dir string) string { return filepath.Join(dir, collectorLockName) }

// WritePid records pid and the port it serves in the pid file, owner-only, as
// "<pid> <port>". The file is replaced by rename, so a symlink at its path is
// replaced rather than followed.
func WritePid(dir string, pid, port int) error {
	path := PidPath(dir)
	if err := usagestate.WriteFileAtomic(path, fmt.Appendf(nil, "%d %d\n", pid, port)); err != nil {
		return fmt.Errorf("monitor: %w", err)
	}
	return nil
}

// ReadPid returns the pid and port in the pid file. A file holding only a pid
// reads as port 0, which means the port is unknown. A missing file is an error
// that satisfies os.IsNotExist. A symlink at the pid path is refused rather
// than followed.
func ReadPid(dir string) (pid, port int, err error) {
	f, err := os.OpenFile(PidPath(dir), os.O_RDONLY|syscall.O_NOFOLLOW, 0) // #nosec G304 -- agtk's own pid file in its state directory
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(string(b))
	if len(fields) == 1 {
		fields = append(fields, "0")
	}
	if len(fields) == 2 {
		var pidErr, portErr error
		pid, pidErr = strconv.Atoi(fields[0])
		port, portErr = strconv.Atoi(fields[1])
		if pidErr == nil && portErr == nil && pid > 0 && port >= 0 {
			return pid, port, nil
		}
	}
	return 0, 0, fmt.Errorf("monitor: %s does not hold a pid and a port", PidPath(dir))
}

// RemovePid removes the pid file only when it holds pid, so a daemon that is
// exiting never deletes the file of the one that replaced it.
func RemovePid(dir string, pid int) error {
	got, _, err := ReadPid(dir)
	if err != nil || got != pid {
		return nil
	}
	return removeIfPresent(PidPath(dir))
}

// RemoveStalePid removes the pid file whatever it holds, while holding the
// collector lock: a collector records its pid only under that lock, so a record
// present while this holds it is stale. When a collector keeps the lock it
// returns ErrBusy and removes nothing: removing a live collector's file orphans
// it.
func RemoveStalePid(dir string) error {
	release, err := acquireLock(CollectorLockPath(dir), collectorLockBound)
	if err != nil {
		return err
	}
	defer release()
	return removeIfPresent(PidPath(dir))
}

func removeIfPresent(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Acquire takes the exclusive monitor lock in dir, which must exist, retrying
// until bound has passed and then returning ErrBusy. The returned function
// releases it.
func Acquire(dir string, bound time.Duration) (func(), error) {
	return acquireLock(LockPath(dir), bound)
}

// CollectorRunning reports whether a collector, serving or draining, holds the
// collector lock in dir, without waiting. The kernel drops the lock when its
// holder dies, so unlike the pid file it is never stale. A free lock is
// released again at once.
func CollectorRunning(dir string) (bool, error) {
	release, err := acquireLock(CollectorLockPath(dir), 0)
	if errors.Is(err, ErrBusy) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	release()
	return false, nil
}

// acquireLock takes the exclusive lock at path, retrying until bound has
// passed and then returning ErrBusy. The returned function releases it; the
// kernel also releases it when the process dies. A symlink at path is refused
// rather than followed.
func acquireLock(path string, bound time.Duration) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, fileMode) // #nosec G304 -- agtk's own lock file in its state directory
	if err != nil {
		return nil, fmt.Errorf("monitor: open %s: %w", path, err)
	}
	deadline := time.Now().Add(bound)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) // #nosec G115 -- a file descriptor fits an int
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, fmt.Errorf("monitor: lock %s: %w", path, err)
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return nil, ErrBusy
		}
		sleep(lockPoll)
	}
}

// PrepareLog opens the collector's log for appending, owner-only. A log above
// 1 MiB is truncated first so it stays bounded across restarts. A symlink at
// the log path is refused rather than followed or truncated.
func PrepareLog(dir string) (*os.File, error) {
	path := LogPath(dir)
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND | syscall.O_NOFOLLOW
	if fi, err := os.Lstat(path); err == nil && fi.Size() > maxLogSize {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, fileMode) // #nosec G304 -- agtk's own log file in its state directory
	if err != nil {
		return nil, fmt.Errorf("monitor: open %s: %w", path, err)
	}
	return f, nil
}
