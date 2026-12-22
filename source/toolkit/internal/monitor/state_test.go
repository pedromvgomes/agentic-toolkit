package monitor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestPidFileIsOwnerOnlyAndReadsBack(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 4242, 47123, 0); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(PidPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", fi.Mode().Perm())
	}
	if pid, port, err := ReadPid(dir); err != nil || pid != 4242 || port != 47123 {
		t.Errorf("ReadPid = %d, %d, %v", pid, port, err)
	}
}

func TestReadPidAcceptsAFileWithoutAPortAndRefusesGarbage(t *testing.T) {
	dir := t.TempDir()
	for content, want := range map[string]int{"4242\n": 4242, "": 0, "x 1": 0, "4242 x": 0, "-1 47123": 0, "0 47123": 0, "1 -2": 0, "1 2 3 4": 0, "1 2 x": 0, "1 2 -3": 0} {
		if err := os.WriteFile(PidPath(dir), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		pid, port, err := ReadPid(dir)
		if pid != want || port != 0 || (err == nil) != (want != 0) {
			t.Errorf("ReadPid(%q) = %d, %d, %v, want pid %d", content, pid, port, err, want)
		}
	}
}

func TestTheRecordedShutdownBoundIsInWholeSecondsRoundedUp(t *testing.T) {
	dir := t.TempDir()
	for bound, want := range map[time.Duration]time.Duration{
		0:                       0,
		time.Nanosecond:         time.Second,
		time.Second:             time.Second,
		1001 * time.Millisecond: 2 * time.Second,
	} {
		if err := WritePid(dir, 4242, 47123, bound); err != nil {
			t.Fatal(err)
		}
		if pid, port, got, err := readRecord(dir); err != nil || pid != 4242 || port != 47123 || got != want {
			t.Errorf("bound %v: readRecord = %d, %d, %v, %v, want bound %v", bound, pid, port, got, err, want)
		}
	}
}

func TestAPidFileWithoutAShutdownBoundReadsAsUnknown(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(PidPath(dir), []byte("4242 47123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if pid, port, bound, err := readRecord(dir); err != nil || pid != 4242 || port != 47123 || bound != 0 {
		t.Errorf("readRecord = %d, %d, %v, %v, want 4242, 47123, 0s", pid, port, bound, err)
	}
}

func TestReadPidReadsABoundedPartOfTheFile(t *testing.T) {
	dir := t.TempDir()
	record := "4242 47123 20"
	padding := strings.Repeat(" ", maxPidSize-len(record))
	if err := os.WriteFile(PidPath(dir), []byte(record+padding+"beyond"), 0o600); err != nil {
		t.Fatal(err)
	}
	if pid, port, err := ReadPid(dir); err != nil || pid != 4242 || port != 47123 {
		t.Errorf("ReadPid = %d, %d, %v, want nothing past %d bytes read", pid, port, err, maxPidSize)
	}
}

// within fails the test unless call returns promptly.
func within(t *testing.T, what string, call func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); call() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s hangs", what)
	}
}

func TestReadPidAndPrepareLogRefuseAFIFO(t *testing.T) {
	dir := t.TempDir()
	for _, path := range []string{PidPath(dir), LogPath(dir)} {
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	refused := func() {
		t.Helper()
		within(t, "ReadPid", func() {
			if _, _, err := ReadPid(dir); !errors.Is(err, errNotRegular) || !strings.Contains(err.Error(), PidPath(dir)) {
				t.Errorf("ReadPid = %v, want a refusal naming %s", err, PidPath(dir))
			}
		})
		within(t, "PrepareLog", func() {
			f, err := PrepareLog(dir)
			if err == nil {
				_ = f.Close()
			}
			if err == nil || !strings.Contains(err.Error(), LogPath(dir)) {
				t.Errorf("PrepareLog = %v, want a refusal naming %s", err, LogPath(dir))
			}
		})
	}
	refused()

	// With a reader on the FIFO the log's open succeeds, so only the file's
	// type refuses it.
	reader, err := os.OpenFile(LogPath(dir), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	refused()
	if _, err := PrepareLog(dir); !errors.Is(err, errNotRegular) {
		t.Errorf("PrepareLog = %v, want errNotRegular", err)
	}
}

func TestRemovePidOnlyRemovesItsOwn(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 7, 47123, 0); err != nil {
		t.Fatal(err)
	}
	if err := RemovePid(dir, 8); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadPid(dir); err != nil {
		t.Fatalf("another pid's removal deleted the file: %v", err)
	}
	if err := RemovePid(dir, 7); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(PidPath(dir)); !os.IsNotExist(err) {
		t.Errorf("own pid not removed: %v", err)
	}
}

func TestRemoveStalePidRemovesWhateverItHolds(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 7, 47123, 0); err != nil {
		t.Fatal(err)
	}
	if err := RemoveStalePid(dir); err != nil {
		t.Fatal(err)
	}
	if err := RemoveStalePid(dir); err != nil {
		t.Errorf("a missing file is not an error: %v", err)
	}
	if _, err := os.Stat(PidPath(dir)); !os.IsNotExist(err) {
		t.Errorf("file remains: %v", err)
	}
}

func TestLockSerialisesHoldersAndGivesUpAfterTheBound(t *testing.T) {
	dir := t.TempDir()
	release, err := Acquire(dir, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(dir, 100*time.Millisecond); !errors.Is(err, ErrBusy) || !strings.Contains(err.Error(), "another monitor command") {
		t.Fatalf("second holder: %v", err)
	}
	release()
	release2, err := Acquire(dir, time.Second)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	release2()
}

func TestCollectorRunningReportsTheHolderAndNeverKeepsTheLock(t *testing.T) {
	dir := t.TempDir()
	for range 2 {
		if held, err := CollectorRunning(dir); err != nil || held {
			t.Fatalf("free lock: %v, %v", held, err)
		}
	}
	release, err := acquireLock(CollectorLockPath(dir), 0)
	if err != nil {
		t.Fatal(err)
	}
	if held, err := CollectorRunning(dir); err != nil || !held {
		t.Errorf("held lock: %v, %v", held, err)
	}
	release()
	if held, err := CollectorRunning(dir); err != nil || held {
		t.Errorf("released lock: %v, %v", held, err)
	}
	if fi, err := os.Stat(CollectorLockPath(dir)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("lock file = %v, %v", fi, err)
	}
}

func TestPrepareLogTruncatesOnlyAboveOneMiB(t *testing.T) {
	dir := t.TempDir()
	write := func(n int) {
		t.Helper()
		if err := os.WriteFile(LogPath(dir), []byte(strings.Repeat("x", n)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	size := func() int64 {
		fi, err := os.Stat(LogPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		return fi.Size()
	}

	write(maxLogSize)
	f, err := PrepareLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if size() != maxLogSize {
		t.Errorf("a log at the limit was truncated: %d", size())
	}

	write(maxLogSize + 1)
	f, err = PrepareLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("hi"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if size() != 2 {
		t.Errorf("an oversized log was not truncated: %d", size())
	}
	if fi, _ := os.Stat(LogPath(dir)); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", fi.Mode().Perm())
	}
}

func TestAcquireAndPrepareLogRefuseSymlinks(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(target, []byte(strings.Repeat("x", maxLogSize+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{LockPath(dir), CollectorLockPath(dir), LogPath(dir)} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Acquire(dir, 100*time.Millisecond); err == nil {
		t.Error("Acquire followed a symlinked lock")
	}
	if held, err := CollectorRunning(dir); err == nil || held {
		t.Errorf("CollectorRunning on a symlinked lock = %v, %v, want false and an error", held, err)
	}
	if f, err := PrepareLog(dir); err == nil {
		_ = f.Close()
		t.Error("PrepareLog followed a symlinked log")
	}
	if fi, err := os.Stat(target); err != nil || fi.Size() != maxLogSize+1 {
		t.Errorf("the symlink target was changed: %v %v", fi, err)
	}
}

func TestWritePidReplacesASymlinkWithoutTouchingItsTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, PidPath(dir)); err != nil {
		t.Fatal(err)
	}
	if err := WritePid(dir, 7, 47123, 0); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "keep\n" {
		t.Errorf("target content = %q", b)
	}
	if fi, _ := os.Stat(target); fi.Mode().Perm() != 0o644 {
		t.Errorf("target mode = %v", fi.Mode().Perm())
	}
	fi, err := os.Lstat(PidPath(dir))
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
		t.Errorf("pid file = %v, %v; want a regular 0600 file", fi, err)
	}
}

func TestReadPidRefusesASymlinkedPidFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("7 47123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, PidPath(dir)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadPid(dir); err == nil {
		t.Error("ReadPid followed a symlinked pid file")
	}
}

// releaseOnSleep replaces the wait between lock attempts with one that takes
// no time and calls release on its nth call. It returns the number of calls.
func releaseOnSleep(t *testing.T, n int, release func()) *int {
	t.Helper()
	calls := 0
	wait := sleep
	t.Cleanup(func() { sleep = wait })
	sleep = func(d time.Duration) {
		if d != lockPoll {
			t.Errorf("slept %v between lock attempts, want %v", d, lockPoll)
		}
		if calls++; calls == n {
			release()
		}
	}
	return &calls
}

func TestAHeldLockIsPolledRatherThanSpunOn(t *testing.T) {
	dir := t.TempDir()
	release, err := Acquire(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	calls := releaseOnSleep(t, 3, release)
	second, err := Acquire(dir, 5*time.Second)
	if err != nil {
		t.Fatalf("Acquire = %v, want the lock released during the third wait", err)
	}
	second()
	if *calls != 3 {
		t.Errorf("waited %d times, want 3", *calls)
	}
}

func TestReadPidReturnsZeroesWithAnError(t *testing.T) {
	missing := t.TempDir()
	unreadable := t.TempDir()
	if err := os.Mkdir(PidPath(unreadable), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"missing": missing, "a directory": unreadable} {
		pid, port, err := ReadPid(dir)
		if err == nil || pid != 0 || port != 0 {
			t.Errorf("%s: ReadPid = %d, %d, %v, want zeroes and an error", name, pid, port, err)
		}
		if os.IsNotExist(err) != (name == "missing") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestWritePidReportsAMissingDirectory(t *testing.T) {
	err := WritePid(filepath.Join(t.TempDir(), "absent"), 7, 47123, 0)
	if err == nil || !strings.HasPrefix(err.Error(), "monitor: ") {
		t.Errorf("WritePid = %v, want a monitor error", err)
	}
}

func TestRemoveStalePidReportsAFileItCannotRemove(t *testing.T) {
	dir := t.TempDir()
	blockPidPath(t, dir)
	if err := RemoveStalePid(dir); err == nil {
		t.Error("RemoveStalePid reported success with the pid path still present")
	}
}

// blockPidPath puts a non-empty directory at dir's pid path, which can be
// neither removed nor replaced by a rename.
func blockPidPath(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(PidPath(dir), "entry"), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestReadRecordReturnsZeroesWithAnError(t *testing.T) {
	for name, content := range map[string]*string{
		"missing":                      nil,
		"a directory":                  nil,
		"a FIFO":                       nil,
		"four fields":                  ptr("1 2 3 4"),
		"a bound that is not a number": ptr("1 2 x"),
		"a negative bound":             ptr("1 2 -3"),
		"a negative port":              ptr("1 -2 3"),
		"a zero pid":                   ptr("0 2 3"),
		"empty":                        ptr(""),
	} {
		dir := t.TempDir()
		switch {
		case content != nil:
			if err := os.WriteFile(PidPath(dir), []byte(*content), 0o600); err != nil {
				t.Fatal(err)
			}
		case name == "a directory":
			if err := os.Mkdir(PidPath(dir), 0o700); err != nil {
				t.Fatal(err)
			}
		case name == "a FIFO":
			if err := syscall.Mkfifo(PidPath(dir), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		pid, port, bound, err := readRecord(dir)
		if err == nil || pid != 0 || port != 0 || bound != 0 {
			t.Errorf("%s: readRecord = %d, %d, %v, %v, want zeroes and an error", name, pid, port, bound, err)
		}
	}
}

func ptr(s string) *string { return &s }
