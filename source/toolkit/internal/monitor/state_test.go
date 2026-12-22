package monitor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPidFileIsOwnerOnlyAndReadsBack(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 4242, 47123); err != nil {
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
	for content, want := range map[string]int{"4242\n": 4242, "": 0, "x 1": 0, "4242 x": 0, "-1 47123": 0, "1 2 3": 0} {
		if err := os.WriteFile(PidPath(dir), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		pid, port, err := ReadPid(dir)
		if pid != want || port != 0 || (err == nil) != (want != 0) {
			t.Errorf("ReadPid(%q) = %d, %d, %v, want pid %d", content, pid, port, err, want)
		}
	}
}

func TestRemovePidOnlyRemovesItsOwn(t *testing.T) {
	dir := t.TempDir()
	if err := WritePid(dir, 7, 47123); err != nil {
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
	if err := WritePid(dir, 7, 47123); err != nil {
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
	if _, err := CollectorRunning(dir); err == nil {
		t.Error("CollectorRunning followed a symlinked lock")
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
	if err := WritePid(dir, 7, 47123); err != nil {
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
