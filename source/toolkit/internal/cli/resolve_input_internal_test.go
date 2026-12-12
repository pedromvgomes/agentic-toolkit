package cli

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// An ephemeral stack has no entry manifest to resolve over when the target is
// a single named stack, so the resolve is refused before anything is read.
func TestASingleNamedStackRefusesEphemeralStacks(t *testing.T) {
	in := &resolveInput{fsys: fstest.MapFS{}, name: "stacks/default.yaml", single: &stack.Stack{}}
	plan, err := in.resolve(nil, resolver.EphemeralStack{FS: fstest.MapFS{}, Path: "try.yaml", Display: "try.yaml"})
	if err == nil || plan != nil {
		t.Fatalf("resolve = %v, %v, want a refusal", plan, err)
	}
	if !strings.Contains(err.Error(), "entry manifest") {
		t.Errorf("the refusal does not say ephemeral stacks need an entry manifest: %v", err)
	}
}
