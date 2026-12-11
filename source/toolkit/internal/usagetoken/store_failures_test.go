//go:build unix

package usagetoken_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// noHome leaves the usage state directory with nothing to be located from.
func noHome(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv(usagetoken.EnvVar, "")
}

func TestEveryPathToTheTokenFileFailsWithoutAStateDirectory(t *testing.T) {
	noHome(t)
	if _, err := usagetoken.File(); err == nil {
		t.Error("File returned no error")
	}
	if _, err := usagetoken.DenyTools(); err == nil {
		t.Error("DenyTools returned no error")
	}
	if _, _, err := usagetoken.Resolve(); err == nil || errors.Is(err, usagetoken.ErrNoToken) {
		t.Errorf("Resolve = %v, want an error locating the state directory", err)
	}
	tok, err := usagetoken.Parse(mint("https://usage.example.com", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := usagetoken.Save(tok); err == nil {
		t.Error("Save returned no error")
	}
}

func TestResolveReportsATokenFileThatCannotBeOpened(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens a mode-000 file")
	}
	path := isolate(t)
	writeTokenFile(t, path, mint("https://usage.example.com", "k1"), 0o000)

	_, _, err := usagetoken.Resolve()
	if err == nil || errors.Is(err, usagetoken.ErrNoToken) || errors.Is(err, usagetoken.ErrInsecureFile) {
		t.Errorf("Resolve = %v, want the open error", err)
	}
}

func TestSaveFailsWhenTheStateDirectoryCannotBeCreated(t *testing.T) {
	base := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(base, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", base)
	tok, err := usagetoken.Parse(mint("https://usage.example.com", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := usagetoken.Save(tok); err == nil {
		t.Error("Save returned no error")
	}
}

func TestSaveOverADirectoryFailsAndLeavesNoTemporaryFile(t *testing.T) {
	path := isolate(t)
	if err := os.MkdirAll(filepath.Join(path, "occupied"), 0o700); err != nil {
		t.Fatal(err)
	}
	tok, err := usagetoken.Parse(mint("https://usage.example.com", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := usagetoken.Save(tok); err == nil {
		t.Fatal("Save over a directory returned no error")
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("the state directory holds %d entries, want the directory alone", len(entries))
	}
}

func TestSameEndpointComparesAnUnparsableEndpointAsWritten(t *testing.T) {
	if !usagetoken.SameEndpoint("http://[::1", "http://[::1") {
		t.Error("an unparsable endpoint is not the same as itself")
	}
	if usagetoken.SameEndpoint("http://[::1", "HTTP://[::1") {
		t.Error("an unparsable endpoint was normalised")
	}
}
