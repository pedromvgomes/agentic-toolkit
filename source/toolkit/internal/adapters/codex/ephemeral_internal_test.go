package codex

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

// Ephemeral reads nothing for a scope it cannot place, and says so.
func TestEphemeralRefusesAnUnknownScope(t *testing.T) {
	got, err := Ephemeral(Options{Scope: Scope(99)})
	if err == nil || got != nil {
		t.Errorf("Ephemeral = %v, %v, want an unknown-scope error", got, err)
	}
}
