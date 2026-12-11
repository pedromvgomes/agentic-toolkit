package tests

import (
	"context"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
)

func TestResumingATranscriptThatIsADirectoryIsAnError(t *testing.T) {
	dir := t.TempDir()
	if _, err := usage.ParseFileFrom(context.Background(), dir, usage.Options{}, usage.Resume{Offset: 1, Digest: "x"}); err == nil {
		t.Error("ParseFileFrom of a directory returned no error")
	}
}

func TestTheSessionCwdOfAMainTranscriptThatIsADirectoryIsTheRowsWithTheError(t *testing.T) {
	cwd, err := usage.SessionCwd(context.Background(), t.TempDir(), func() string { return "/from/rows" })
	if err == nil || cwd != "/from/rows" {
		t.Errorf("SessionCwd = %q, %v; want the rows' cwd beside the read error", cwd, err)
	}
}
