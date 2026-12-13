//go:build unix

package usagetoken

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// stateDirReady creates the state directory of an isolated store and returns
// the token file's path.
func stateDirReady(t *testing.T) string {
	t.Helper()
	path := isolateRemove(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// swapStateDir runs swap on the state directory between Save's or Remove's
// check of it and its open of it.
func swapStateDir(t *testing.T, swap func(dir string) error) {
	t.Helper()
	beforeOpenStateDir = func(dir string) {
		if err := swap(dir); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { beforeOpenStateDir = func(string) {} })
}

func TestSaveAcceptsATokenWhoseFileIsExactlyTheReadBoundAndReadsItBackWhole(t *testing.T) {
	path := isolateRemove(t)
	tok := Token{raw: strings.Repeat("a", maxFileSize-1)}

	got, err := Save(tok)
	if err != nil || got != path {
		t.Fatalf("Save = %q, %v; want %q, nil for a token whose file is %d bytes", got, err, path, maxFileSize)
	}
	raw, err := readFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != tok.String()+"\n" {
		t.Errorf("readFile returned %d bytes, want the whole %d-byte file", len(raw), maxFileSize)
	}
}

func TestSaveRefusesATokenOneByteOverTheReadBoundWithNoPathAndTheBoundStated(t *testing.T) {
	path := isolateRemove(t)
	tok := Token{raw: strings.Repeat("a", maxFileSize)}

	got, err := Save(tok)
	if err == nil {
		t.Fatalf("Save accepted a token whose file would be %d bytes", maxFileSize+1)
	}
	if got != "" {
		t.Errorf("Save path = %q, want none beside the error", got)
	}
	want := fmt.Sprintf("the token is %d bytes, more than the %d a token file holds", maxFileSize, maxFileSize-1)
	if !strings.Contains(err.Error(), want) {
		t.Errorf("Save error %q does not say %q", err, want)
	}
	if _, err := os.Lstat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refusal created the state directory: %v", err)
	}
}

func TestSaveReturnsNoPathBesideTheErrorForAStateDirectoryOthersCanWrite(t *testing.T) {
	path := stateDirReady(t)
	if err := os.Chmod(filepath.Dir(path), 0o777); err != nil {
		t.Fatal(err)
	}
	got, err := Save(Token{raw: "agtk's token"})
	if err == nil {
		t.Fatal("Save wrote to a state directory of mode 0777")
	}
	if got != "" {
		t.Errorf("Save path = %q, want none beside the error", got)
	}
}

func TestSaveReturnsNoPathBesideTheErrorForAStateDirectorySwappedAfterItWasChecked(t *testing.T) {
	path := stateDirReady(t)
	elsewhere := t.TempDir()
	swapStateDir(t, func(dir string) error {
		if err := os.Rename(dir, dir+".moved"); err != nil {
			return err
		}
		return os.Symlink(elsewhere, dir)
	})

	got, err := Save(Token{raw: "agtk's token"})
	if err == nil || !strings.Contains(err.Error(), "changed while it was opened") {
		t.Fatalf("Save = %v, want the swapped state directory refused", err)
	}
	if got != "" {
		t.Errorf("Save path = %q, want none beside the error", got)
	}
	if _, err := os.Lstat(filepath.Join(elsewhere, filepath.Base(path))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Save wrote through the swapped state directory: %v", err)
	}
}

func TestSaveFailsWithNoPathWhenTheStateDirectoryIsRemovedAfterItWasChecked(t *testing.T) {
	path := stateDirReady(t)
	swapStateDir(t, os.Remove)

	got, err := Save(Token{raw: "agtk's token"})
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("Save = %v, want a failure naming %s", err, path)
	}
	if got != "" {
		t.Errorf("Save path = %q, want none beside the error", got)
	}
	if _, err := os.Lstat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Save recreated the removed state directory: %v", err)
	}
}

// withFileSizeLimit caps the size of a file this process writes at limit
// bytes until the test ends. A write past the cap fails with EFBIG: the
// runtime does not let the SIGXFSZ it also raises end the process.
func withFileSizeLimit(t *testing.T, limit uint64) {
	t.Helper()
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
	capped := old
	capped.Cur = limit
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &capped); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
			t.Errorf("restore the file size limit: %v", err)
		}
	})
}

func TestSaveWhoseWriteFailsKeepsTheStoredTokenAndLeavesNoTemporaryFile(t *testing.T) {
	path := isolateRemove(t)
	if _, err := Save(Token{raw: "stored"}); err != nil {
		t.Fatal(err)
	}
	next := Token{raw: strings.Repeat("n", 64)}

	withFileSizeLimit(t, 8)
	got, err := Save(next)
	if err == nil {
		t.Fatal("Save reported success for a write that cannot complete")
	}
	if got != "" {
		t.Errorf("Save path = %q, want none beside the error", got)
	}
	if !strings.Contains(err.Error(), path) || strings.Contains(err.Error(), next.String()) {
		t.Errorf("Save error %q does not name %s, or carries the token", err, path)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "stored\n" {
		t.Errorf("the token file holds %q, %v; want the stored token", data, err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("the state directory holds %v, want the token file alone", entries)
	}
}

func TestCreateTempReturnsNoFileAndNoNameWhenTheDirectoryIsGone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}

	f, name, err := createTemp(root)
	if err == nil {
		_ = f.Close()
		t.Fatal("createTemp created a file in a directory that was removed")
	}
	if f != nil || name != "" {
		t.Errorf("createTemp = (%v, %q), want no file and no name beside the error", f, name)
	}
	if err := writeFileAtomic(root, filepath.Join(dir, fileName), []byte("t\n")); err == nil || !strings.Contains(err.Error(), dir) {
		t.Errorf("writeFileAtomic = %v, want a failure naming the token file", err)
	}
}

func TestRemoveReportsAStateDirectoryThatIsARegularFile(t *testing.T) {
	path := isolateRemove(t)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	removed, err := Remove()
	if err == nil || removed || !strings.Contains(err.Error(), "is not a directory") {
		t.Errorf("Remove = (%v, %v), want the state directory refused as not a directory", removed, err)
	}
	if data, err := os.ReadFile(dir); err != nil || string(data) != "not a directory" {
		t.Errorf("the file at the state directory is %q, %v; want it untouched", data, err)
	}
}

func TestRemoveReportsAStateDirectoryBeneathARegularFile(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", blocker)
	t.Setenv(EnvVar, "")
	removed, err := Remove()
	if err == nil || removed || !strings.Contains(err.Error(), blocker) {
		t.Errorf("Remove = (%v, %v), want a failure naming the state root %s", removed, err, blocker)
	}
}

func TestRemoveReportsNothingRemovedWhenTheStateDirectoryIsRemovedAfterItWasChecked(t *testing.T) {
	stateDirReady(t)
	swapStateDir(t, os.Remove)
	removed, err := Remove()
	if err != nil || removed {
		t.Errorf("Remove = (%v, %v), want (false, nil)", removed, err)
	}
}

func TestRemoveRefusesAStateDirectoryReplacedByAFileAfterItWasChecked(t *testing.T) {
	path := stateDirReady(t)
	swapStateDir(t, func(dir string) error {
		if err := os.Remove(dir); err != nil {
			return err
		}
		return os.WriteFile(dir, []byte("not a directory"), 0o600)
	})
	removed, err := Remove()
	if err == nil || removed || !strings.Contains(err.Error(), path) {
		t.Errorf("Remove = (%v, %v), want a failure naming %s", removed, err, path)
	}
}

// accessible reports whether this process can create and remove an entry in
// dir, which a mode without write permission denies to every account but one
// that bypasses permission checks.
func accessible(t *testing.T, dir string) bool {
	t.Helper()
	probe := filepath.Join(dir, ".probe")
	if err := os.WriteFile(probe, nil, 0o600); err != nil {
		return false
	}
	return os.Remove(probe) == nil
}

func TestRemoveFailsAndKeepsTheTokenWhenTheStateDirectoryRefusesTheUnlink(t *testing.T) {
	path := stateDirReady(t)
	dir := filepath.Dir(path)
	if err := os.WriteFile(path, []byte("agtk's\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	writable := accessible(t, dir)

	removed, err := Remove()
	if writable {
		if err != nil || !removed {
			t.Errorf("Remove = (%v, %v) in a directory this process can write, want (true, nil)", removed, err)
		}
		return
	}
	if err == nil || removed || !strings.Contains(err.Error(), path) {
		t.Errorf("Remove = (%v, %v), want a failure naming %s", removed, err, path)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "agtk's\n" {
		t.Errorf("the token file is %q, %v; want it untouched", data, err)
	}
}

func TestRemoveAndCheckDestinationFailWhenTheStateDirectoryCannotBeSearched(t *testing.T) {
	path := stateDirReady(t)
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	_, searchErr := os.Lstat(path)
	searchable := !errors.Is(searchErr, os.ErrPermission)

	removed, err := Remove()
	if searchable != (err == nil) || removed {
		t.Errorf("Remove = (%v, %v) with the state directory searchable: %v", removed, err, searchable)
	}
	err = CheckDestination()
	if searchable != (err == nil) {
		t.Errorf("CheckDestination = %v with the state directory searchable: %v", err, searchable)
	}
	if err != nil && !strings.Contains(err.Error(), path) {
		t.Errorf("CheckDestination error %q does not name %s", err, path)
	}
}

func TestCheckDestinationFailsWhenTheStateDirectoryCannotBeOpened(t *testing.T) {
	path := stateDirReady(t)
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	f, openErr := os.Open(dir)
	if openErr == nil {
		_ = f.Close()
	}

	err := CheckDestination()
	if (openErr == nil) != (err == nil) {
		t.Errorf("CheckDestination = %v, opening the state directory = %v; want both to fail or neither", err, openErr)
	}
	if err != nil && !strings.Contains(err.Error(), path) {
		t.Errorf("CheckDestination error %q does not name %s", err, path)
	}
}

func TestCheckDestinationFailsWithoutAStateDirectoryToLocate(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv(EnvVar, "")
	if err := CheckDestination(); err == nil {
		t.Error("CheckDestination passed with no state directory to locate")
	}
}

func TestRemoveFailsWithoutAStateDirectoryToLocate(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv(EnvVar, "")
	if removed, err := Remove(); err == nil || removed {
		t.Errorf("Remove = (%v, %v), want a failure with no state directory to locate", removed, err)
	}
}
