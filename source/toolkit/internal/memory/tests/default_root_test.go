package tests

import (
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/memory"
)

// TestDefaultRootIsOutsideEveryRenderedTree: a store is committed content,
// and a rendered root is ignored wholesale by the repos that render into it,
// so a default pointing inside one produces notes that are never committed
// and says nothing about it.
func TestDefaultRootIsOutsideEveryRenderedTree(t *testing.T) {
	for _, rendered := range []string{".claude", ".codex", ".agents"} {
		if memory.DefaultRoot == rendered || strings.HasPrefix(memory.DefaultRoot, rendered+"/") {
			t.Errorf("DefaultRoot %q sits inside the rendered tree %q", memory.DefaultRoot, rendered)
		}
	}
	// A memory store is agentic content, so it sits in the toolkit namespace
	// with the rest of a repo's agentic content.
	if !strings.HasPrefix(memory.DefaultRoot, ".agentic-toolkit/") {
		t.Errorf("DefaultRoot %q is outside the toolkit namespace", memory.DefaultRoot)
	}
}
