package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The feature flow is adoptable without the default stack, and a cloud session running it has
// the permission to push to the branches it writes.
func TestFeatureFlowStackStandsOnItsOwn(t *testing.T) {
	apply := renderStack(t, "feature-flow")

	if _, err := os.Stat(filepath.Join(apply, ".claude/skills/implement-backlog-item/SKILL.md")); err != nil {
		t.Errorf("implement-backlog-item did not render: %v", err)
	}
	memory, err := os.ReadFile(filepath.Join(apply, "CLAUDE.md"))
	if err != nil {
		t.Fatalf("no CLAUDE.md: %v", err)
	}
	if !strings.Contains(string(memory), "## Pushing from a cloud session") {
		t.Errorf("CLAUDE.md does not permit the flow's pushes:\n%s", memory)
	}
}
