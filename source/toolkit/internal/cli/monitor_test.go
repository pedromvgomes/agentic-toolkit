package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMonitorSettingsReturnsNoDirectoryWhenItIsNotUsable(t *testing.T) {
	state := t.TempDir()
	dir := filepath.Join(state, "agentic-toolkit", "usage")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", state)

	_, got, err := monitorSettings(context.Background())
	if err == nil || got != "" {
		t.Errorf("monitorSettings = %q, %v, want an empty directory and an error", got, err)
	}
}
