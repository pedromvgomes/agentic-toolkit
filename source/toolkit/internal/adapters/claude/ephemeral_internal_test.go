package claude

import (
	"reflect"
	"testing"
)

// The union keeps the current render's stacks first, in their order, and
// adds each earlier one it lacks once.
func TestUnionEphemeralKeepsCurrentFirstAndAddsWhatOnlyPreviousHolds(t *testing.T) {
	got := unionEphemeral([]string{"b.yaml", "c.yaml"}, []string{"a.yaml", "b.yaml", "a.yaml"})
	want := []string{"b.yaml", "c.yaml", "a.yaml"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("unionEphemeral = %v, want %v", got, want)
	}
}
