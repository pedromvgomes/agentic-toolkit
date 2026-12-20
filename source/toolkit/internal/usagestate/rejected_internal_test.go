//go:build unix

package usagestate

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// entryOf returns a newline-ended entry of n bytes.
func entryOf(n int) []byte {
	return append(bytes.Repeat([]byte("x"), n-1), '\n')
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return fi.Size()
}

func TestAnEntryOfExactlyTheLogLimitIsWrittenToAnEmptyLogWithoutRotating(t *testing.T) {
	dir := t.TempDir()
	if err := appendLog(dir, "t.log", [][]byte{entryOf(logLimit)}); err != nil {
		t.Fatalf("appendLog: %v", err)
	}
	path := filepath.Join(dir, "t.log")
	if got := fileSize(t, path); got != logLimit {
		t.Errorf("log holds %d bytes, want %d", got, logLimit)
	}
	if _, err := os.Stat(path + rotatedSuffix); !os.IsNotExist(err) {
		t.Errorf("an empty log was rotated: stat err = %v", err)
	}
}

func TestAnEntryLongerThanTheLogLimitIsNotWritten(t *testing.T) {
	dir := t.TempDir()
	if err := appendLog(dir, "t.log", [][]byte{entryOf(logLimit + 1), entryOf(10)}); err != nil {
		t.Fatalf("appendLog: %v", err)
	}
	if got := fileSize(t, filepath.Join(dir, "t.log")); got != 10 {
		t.Errorf("log holds %d bytes, want only the 10-byte entry", got)
	}
}

func TestAnEntryThatFillsALogExactlyToTheLimitDoesNotRotateIt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.log")
	if err := os.WriteFile(path, entryOf(logLimit-10), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := appendLog(dir, "t.log", [][]byte{entryOf(10)}); err != nil {
		t.Fatalf("appendLog: %v", err)
	}
	if got := fileSize(t, path); got != logLimit {
		t.Errorf("log holds %d bytes, want %d", got, logLimit)
	}
	if _, err := os.Stat(path + rotatedSuffix); !os.IsNotExist(err) {
		t.Errorf("a log that fits its entry was rotated: stat err = %v", err)
	}
}

func TestAnEntryThatOverfillsALogByOneByteRotatesIt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.log")
	if err := os.WriteFile(path, entryOf(logLimit-10), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := appendLog(dir, "t.log", [][]byte{entryOf(11)}); err != nil {
		t.Fatalf("appendLog: %v", err)
	}
	if got := fileSize(t, path); got != 11 {
		t.Errorf("log holds %d bytes, want only the new entry", got)
	}
	if got := fileSize(t, path+rotatedSuffix); got != logLimit-10 {
		t.Errorf("rotated log holds %d bytes, want %d", got, logLimit-10)
	}
}

func TestOpeningAnEmptyLogReportsSizeZero(t *testing.T) {
	f, size, err := openLog(filepath.Join(t.TempDir(), "t.log"))
	if err != nil {
		t.Fatalf("openLog: %v", err)
	}
	defer f.Close()
	if size != 0 {
		t.Errorf("size of an empty log = %d, want 0", size)
	}
}

func TestOpeningALogThatCannotBeOpenedReturnsNoFileAndSizeZero(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("x\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	f, size, err := openLog(link)
	if err == nil || f != nil || size != 0 {
		t.Errorf("openLog of a symlink = %v, %d, %v; want no file, size 0 and an error", f, size, err)
	}
}

func TestOpeningALogThatIsNotARegularFileReturnsNoFileAndSizeZero(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "t.log")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	f, size, err := openLog(fifo)
	if err == nil || f != nil || size != 0 {
		t.Errorf("openLog of a fifo = %v, %d, %v; want no file, size 0 and an error", f, size, err)
	}
}

func TestABatchFileThatCannotBeReadIsNotPresent(t *testing.T) {
	dir := t.TempDir()
	b := Batch{Number: 1, ID: "x"}
	if err := os.MkdirAll(filepath.Join(outboxDir(dir), batchFileName(b.Number)), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	present, err := batchPresent(dir, b)
	if err == nil || present {
		t.Errorf("batchPresent = %v, %v; want not present and an error", present, err)
	}
}

// cpuTime is the user and system CPU time this process has used.
func cpuTime(t *testing.T) time.Duration {
	t.Helper()
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		t.Fatalf("getrusage: %v", err)
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

func TestWaitingForTheLogLockPausesBetweenAttemptsInsteadOfSpinning(t *testing.T) {
	dir := t.TempDir()
	holder, err := os.OpenFile(filepath.Join(dir, logLockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	if err := syscall.Flock(int(holder.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}

	before := cpuTime(t)
	f, err := acquireLog(dir)
	used := cpuTime(t) - before
	if err != ErrBusy {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("acquireLog = %v, want ErrBusy", err)
	}
	// Retrying without a pause burns CPU for the whole of lockWait.
	if used > lockWait/4 {
		t.Errorf("waiting for the lock used %v of CPU, want it to sleep between attempts", used)
	}
}
