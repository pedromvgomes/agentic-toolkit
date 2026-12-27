package gitremote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAnEndedContextRunsNoGitCommandAndReturnsNoOutput(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err := git(ctx, t.TempDir(), "--version")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if out != "" {
		t.Errorf("output = %q, want none: git was not run", out)
	}
}

// Killing git does not close a pipe its child holds, so the wait on that pipe
// is bounded.
func TestAChildHoldingGitsOutputPipeDoesNotHoldTheCaller(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nsleep 5\n:\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := git(ctx, t.TempDir(), "--version"); err == nil {
		t.Error("err = nil, want the killed command's failure")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("git took %s, want it bounded by WaitDelay", took)
	}
}
