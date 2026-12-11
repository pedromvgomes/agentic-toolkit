package gitremote

import (
	"context"
	"errors"
	"testing"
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
