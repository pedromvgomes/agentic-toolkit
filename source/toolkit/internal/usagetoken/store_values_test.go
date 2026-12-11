//go:build unix

package usagetoken_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

func parsedToken(t *testing.T) usagetoken.Token {
	t.Helper()
	tok, err := usagetoken.Parse(mint("https://usage.example.com", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestFileReturnsNoPathBesideTheErrorWhenTheStateDirectoryCannotBeLocated(t *testing.T) {
	noHome(t)
	path, err := usagetoken.File()
	if err == nil {
		t.Fatal("File returned no error")
	}
	if path != "" {
		t.Errorf("File path = %q, want none beside the error", path)
	}
}

func TestSaveReturnsNoPathBesideTheErrorForTheZeroToken(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path, err := usagetoken.Save(usagetoken.Token{})
	if err == nil {
		t.Fatal("Save returned no error")
	}
	if path != "" {
		t.Errorf("Save path = %q, want none beside the error", path)
	}
}

func TestSaveReturnsNoPathBesideTheErrorWhenTheStateDirectoryCannotBeLocated(t *testing.T) {
	noHome(t)
	path, err := usagetoken.Save(parsedToken(t))
	if err == nil {
		t.Fatal("Save returned no error")
	}
	if path != "" {
		t.Errorf("Save path = %q, want none beside the error", path)
	}
}

func TestSaveReturnsNoPathBesideTheErrorWhenTheStateDirectoryCannotBeCreated(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", blocker)
	path, err := usagetoken.Save(parsedToken(t))
	if err == nil {
		t.Fatal("Save returned no error")
	}
	if path != "" {
		t.Errorf("Save path = %q, want none beside the error", path)
	}
}

func TestSaveReturnsNoPathBesideTheErrorWhenTheTokenFileCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", base)
	dir, err := usagetoken.File()
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Dir(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	path, err := usagetoken.Save(parsedToken(t))
	if err == nil {
		t.Fatal("Save returned no error")
	}
	if path != "" {
		t.Errorf("Save path = %q, want none beside the error", path)
	}
}
