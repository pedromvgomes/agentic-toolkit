//go:build unix

package usagetoken

import (
	"os"
	"path/filepath"
	"testing"
)

// isolateRemove points the usage state directory at a fresh temporary root
// and returns the token file's path. These tests sit inside the package to
// reach beforeOpenStateDir, so they cannot use the external tests' helpers.
func isolateRemove(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv(EnvVar, "")
	path, err := File()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRemoveReportsNothingRemovedWhenTheStateDirectoryIsAbsent(t *testing.T) {
	isolateRemove(t)
	removed, err := Remove()
	if err != nil || removed {
		t.Errorf("Remove = (%v, %v), want (false, nil)", removed, err)
	}
}

func TestRemoveReportsNothingRemovedWhenTheTokenFileIsAbsent(t *testing.T) {
	path := isolateRemove(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	removed, err := Remove()
	if err != nil || removed {
		t.Errorf("Remove = (%v, %v), want (false, nil)", removed, err)
	}
}

func TestRemoveDeletesTheTokenFile(t *testing.T) {
	path := isolateRemove(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("a token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	removed, err := Remove()
	if err != nil || !removed {
		t.Fatalf("Remove = (%v, %v), want (true, nil)", removed, err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("the token file is still there: %v", err)
	}
}

func TestRemoveRefusesASymlinkedStateDirectoryAndLeavesItsTargetAlone(t *testing.T) {
	path := isolateRemove(t)
	elsewhere := t.TempDir()
	target := filepath.Join(elsewhere, "token")
	if err := os.WriteFile(target, []byte("not agtk's\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Dir(path)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	removed, err := Remove()
	if err == nil || removed {
		t.Errorf("Remove = (%v, %v), want the symlinked state directory refused", removed, err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "not agtk's\n" {
		t.Errorf("the symlink's target file is %q, %v; want it untouched", data, err)
	}
}

func TestRemoveRefusesADirectoryAtTheTokenPath(t *testing.T) {
	path := isolateRemove(t)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	removed, err := Remove()
	if err == nil || removed {
		t.Errorf("Remove = (%v, %v), want the directory refused", removed, err)
	}
	if info, err := os.Lstat(path); err != nil || !info.IsDir() {
		t.Errorf("the directory at the token path is gone: %v", err)
	}
}

func TestRemoveRefusesAStateDirectorySwappedForASymlinkAfterItWasChecked(t *testing.T) {
	path := isolateRemove(t)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("agtk's\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	elsewhere := t.TempDir()
	target := filepath.Join(elsewhere, "token")
	if err := os.WriteFile(target, []byte("not agtk's\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	moved := dir + ".moved"
	beforeOpenStateDir = func(string) {
		if err := os.Rename(dir, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, dir); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { beforeOpenStateDir = func(string) {} })

	removed, err := Remove()
	if err == nil || removed {
		t.Errorf("Remove = (%v, %v), want the swapped state directory refused", removed, err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "not agtk's\n" {
		t.Errorf("the symlink's target file is %q, %v; want it untouched", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(moved, "token")); err != nil || string(data) != "agtk's\n" {
		t.Errorf("the checked directory's token file is %q, %v; want it untouched", data, err)
	}
}
