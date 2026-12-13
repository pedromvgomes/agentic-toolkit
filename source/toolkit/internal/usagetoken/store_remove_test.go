//go:build unix

package usagetoken_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

func TestRemoveReportsNothingRemovedWhenTheStateDirectoryIsAbsent(t *testing.T) {
	isolate(t)
	removed, err := usagetoken.Remove()
	if err != nil || removed {
		t.Errorf("Remove = (%v, %v), want (false, nil)", removed, err)
	}
}

func TestRemoveReportsNothingRemovedWhenTheTokenFileIsAbsent(t *testing.T) {
	path := isolate(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	removed, err := usagetoken.Remove()
	if err != nil || removed {
		t.Errorf("Remove = (%v, %v), want (false, nil)", removed, err)
	}
}

func TestRemoveDeletesTheTokenFile(t *testing.T) {
	path := isolate(t)
	writeTokenFile(t, path, mint("https://usage.example.com", "k1"), 0o600)
	removed, err := usagetoken.Remove()
	if err != nil || !removed {
		t.Fatalf("Remove = (%v, %v), want (true, nil)", removed, err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("the token file is still there: %v", err)
	}
}

func TestRemoveRefusesASymlinkedStateDirectoryAndLeavesItsTargetAlone(t *testing.T) {
	path := isolate(t)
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
	removed, err := usagetoken.Remove()
	if err == nil || removed {
		t.Errorf("Remove = (%v, %v), want the symlinked state directory refused", removed, err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "not agtk's\n" {
		t.Errorf("the symlink's target file is %q, %v; want it untouched", data, err)
	}
}

func TestRemoveRefusesADirectoryAtTheTokenPath(t *testing.T) {
	path := isolate(t)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	removed, err := usagetoken.Remove()
	if err == nil || removed {
		t.Errorf("Remove = (%v, %v), want the directory refused", removed, err)
	}
	if info, err := os.Lstat(path); err != nil || !info.IsDir() {
		t.Errorf("the directory at the token path is gone: %v", err)
	}
}
