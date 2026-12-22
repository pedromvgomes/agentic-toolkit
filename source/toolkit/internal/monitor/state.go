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

	// maxPidSize is how much of the pid file is read; a record is far shorter.
	maxPidSize = 128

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

var errNotRegular = errors.New("not a regular file")

// PidPath is the collector's pid file in dir.
func PidPath(dir string) string { return filepath.Join(dir, pidFileName) }

// LogPath is the collector's log file in dir.
func LogPath(dir string) string { return filepath.Join(dir, logFileName) }

// LockPath is the lock serialising start and stop in dir.
func LockPath(dir string) string { return filepath.Join(dir, lockName) }

// CollectorLockPath is the lock a collector holds in dir for its whole life.
func CollectorLockPath(dir string) string { return filepath.Join(dir, collectorLockName) }

// WritePid records pid, the port it serves and the bound on its shutdown in
// the pid file, owner-only, as "<pid> <port> <bound>" with the bound in whole
// seconds, rounded up. The file is replaced by rename, so a symlink at its path
// is replaced rather than followed.
func WritePid(dir string, pid, port int, bound time.Duration) error {
	seconds := (bound + time.Second - 1) / time.Second
	if err := usagestate.WriteFileAtomic(PidPath(dir), fmt.Appendf(nil, "%d %d %d\n", pid, port, seconds)); err != nil {
		return fmt.Errorf("monitor: %w", err)
	}
	return nil
}

// ReadPid returns the pid and port in the pid file. A file holding only a pid
// reads as port 0, which means the port is unknown. A missing file is an error
// that satisfies os.IsNotExist. A symlink, FIFO or other non-regular file at
// the pid path is refused rather than followed or waited on.
func ReadPid(dir string) (pid, port int, err error) {
	pid, port, _, err = readRecord(dir)
	return pid, port, err
}

// readRecord is ReadPid with the recorded shutdown bound, which is 0, meaning
// unknown, in a file that holds none.
func readRecord(dir string) (pid, port int, bound time.Duration, err error) {
	path := PidPath(dir)
	b, err := readRegular(path, maxPidSize)
	if err != nil {
		return 0, 0, 0, err
	}
	malformed := fmt.Errorf("monitor: %s does not hold a pid, a port and a shutdown bound", path)
	var values [3]int
	fields := strings.Fields(string(b))
	if len(fields) > len(values) {
		return 0, 0, 0, malformed
	}
	for i, field := range fields {
		v, err := strconv.Atoi(field)
		if err != nil || v < 0 {
			return 0, 0, 0, malformed
		}
		values[i] = v
	}
	if values[0] == 0 {
		return 0, 0, 0, malformed
	}
	return values[0], values[1], time.Duration(values[2]) * time.Second, nil
}

// readRegular returns at most limit bytes of the regular file at path.
func readRegular(path string, limit int64) ([]byte, error) {
	f, err := openRegular(path, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, limit))
}

// openRegular opens the file at path, owner-only when flags create it, and
// refuses anything but a regular file. A symlink is not followed, and the open
// does not block, so a FIFO is refused rather than waited on under the monitor
// lock.
func openRegular(path string, flags int) (*os.File, error) {
	f, err := os.OpenFile(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, fileMode) // #nosec G304 -- agtk's own file in its state directory
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = &os.PathError{Op: "open", Path: path, Err: errNotRegular}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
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
// 1 MiB is truncated first so it stays bounded across restarts. A symlink, FIFO
// or other non-regular file at the log path is refused rather than followed,
// truncated or waited on.
func PrepareLog(dir string) (*os.File, error) {
	path := LogPath(dir)
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if fi, err := os.Lstat(path); err == nil && fi.Size() > maxLogSize {
		flags |= os.O_TRUNC
	}
	f, err := openRegular(path, flags)
	if err != nil {
		return nil, fmt.Errorf("monitor: open %s: %w", path, err)
	}
	return f, nil
}
