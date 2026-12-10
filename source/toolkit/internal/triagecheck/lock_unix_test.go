//go:build unix

package triagecheck

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// useFlock makes lockLedger take its lock through f for the rest of the test.
func useFlock(t *testing.T, f func(fd, how int) error) {
	t.Helper()
	saved := flock
	flock = f
	t.Cleanup(func() { flock = saved })
}

// A lock interrupted by a signal is taken again, so an interruption never
// refuses a command that would have got the lock.
func TestAnInterruptedLockIsTakenAgain(t *testing.T) {
	calls := 0
	useFlock(t, func(fd, how int) error {
		calls++
		if calls == 1 {
			return syscall.EINTR
		}
		return syscall.Flock(fd, how)
	})
	unlock, err := lockLedger(filepath.Join(t.TempDir(), "local.json"))
	if err != nil {
		t.Fatalf("an interrupted lock was not taken again: %v", err)
	}
	unlock()
	if calls != 2 {
		t.Errorf("flock was called %d times, want 2", calls)
	}
}

// A lock the system refuses fails the command, naming the lock file, and
// hands back nothing to release.
func TestALockTheSystemRefusesFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "local.json")
	calls := 0
	useFlock(t, func(int, int) error { calls++; return syscall.ENOLCK })
	unlock, err := lockLedger(path)
	if !errors.Is(err, syscall.ENOLCK) || !strings.Contains(err.Error(), "lock the ledger's lock "+path+".lock") {
		t.Fatalf("a refused flock returned %v", err)
	}
	if unlock != nil {
		t.Error("a refused flock returned a release function")
	}
	if calls != 1 {
		t.Errorf("a refused flock was tried %d times, want 1", calls)
	}
}

// A ledger whose directory cannot be made has no lock, and the lock file is
// not created anywhere else.
func TestALockWhoseDirectoryCannotBeMadeFails(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "feat"), []byte("a file, not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockLedger(filepath.Join(dir, "feat", "local.json"))
	if err == nil {
		unlock()
		t.Fatal("a lock under a file was taken")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.lock")); len(left) != 0 {
		t.Errorf("a lock file was created elsewhere: %v", left)
	}
}
