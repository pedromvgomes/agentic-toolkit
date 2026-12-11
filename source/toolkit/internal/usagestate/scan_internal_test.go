//go:build unix

package usagestate

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// corruptScanInUnmovableDir returns a state directory holding a corrupt scan
// file that cannot be moved aside, because the directory is read-only.
func corruptScanInUnmovableDir(t *testing.T) string {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, scanFileName), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	return dir
}

func TestLoadScanReturnsNoStampsAndNoNameWhenTheCorruptFileCannotBeMovedAside(t *testing.T) {
	stamps, q, err := loadScan(corruptScanInUnmovableDir(t))
	if err == nil {
		t.Fatal("loadScan returned no error")
	}
	if stamps != nil || q != "" {
		t.Errorf("loadScan = (%v, %q), want no stamps and no quarantine name beside the error", stamps, q)
	}
}

func TestPruneScanReturnsNothingDroppedAndNoNameWhenTheCorruptFileCannotBeMovedAside(t *testing.T) {
	dropped, q, err := pruneScan(corruptScanInUnmovableDir(t))
	if err == nil {
		t.Fatal("pruneScan returned no error")
	}
	if dropped != 0 || q != "" {
		t.Errorf("pruneScan = (%d, %q), want 0 dropped and no quarantine name beside the error", dropped, q)
	}
}

func TestPruneScanDropsNothingFromAScanFileWhoseTranscriptsAllExist(t *testing.T) {
	dir := t.TempDir()
	transcript := filepath.Join(t.TempDir(), "a.jsonl")
	if err := os.WriteFile(transcript, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveScan(dir, map[string]ScanRecord{transcript: {Stamp: ScanStamp{Size: 2}}}); err != nil {
		t.Fatal(err)
	}
	dropped, q, err := pruneScan(dir)
	if err != nil || dropped != 0 || q != "" {
		t.Errorf("pruneScan = (%d, %q, %v), want (0, \"\", nil)", dropped, q, err)
	}
}

func TestPruneScanWithNoScanFileDropsNothing(t *testing.T) {
	dropped, q, err := pruneScan(t.TempDir())
	if err != nil || dropped != 0 || q != "" {
		t.Errorf("pruneScan = (%d, %q, %v), want (0, \"\", nil)", dropped, q, err)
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
